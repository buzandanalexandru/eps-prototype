package outbox

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
)

// StreamMaxLen trims every stream (approximately) to this many entries.
const StreamMaxLen = 1_000_000

// RelayLockID is the advisory lock that keeps relays from running side by side, so each topic's
// events reach the stream in the order they were recorded.
const RelayLockID = 7_340_001

var relayed = metrics.NewCounter("eps_outbox_relayed_total", "Outbox events published to Redis Streams.")

// Relay moves recorded events to Redis Streams (at least once: a crash between publishing and
// marking resends, and consumers drop the repeat by event id).
type Relay struct {
	Pool  *pgxpool.Pool
	Redis *redis.Client
	Log   *slog.Logger
	Batch int // per organiser per round (default 500)
	// AfterPublish, when set, runs after the events are in the stream and before they are marked
	// sent (tests use it to simulate a crash).
	AfterPublish func() error
	// PurgeEvery is how often an organiser's relayed rows older than 7 days are deleted (default
	// one minute). Step 12's load test found the purge, run after every batch, was Postgres's
	// largest cost at a sale's pace: the 7-day filter has no index, so each run scanned the outbox.
	PurgeEvery time.Duration
	Now        func() time.Time // tests

	mu     sync.Mutex
	purged map[string]time.Time
}

// purgeDue reports whether the organiser's old rows are due for deletion, and records the run.
func (r *Relay) purgeDue(org string) bool {
	every := r.PurgeEvery
	if every <= 0 {
		every = time.Minute
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.purged == nil {
		r.purged = map[string]time.Time{}
	}
	if last, ok := r.purged[org]; ok && now.Sub(last) < every {
		return false
	}
	r.purged[org] = now
	return true
}

// RunOnce publishes every pending event once and returns how many it published.
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	batch := r.Batch
	if batch <= 0 {
		batch = 500
	}
	var orgs []string
	err := db.WithTx(ctx, r.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select organiser_id::text from sales.outbox_organisers(1000)")
		if err != nil {
			return err
		}
		orgs, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return 0, err
	}
	total := 0
	for _, org := range orgs {
		for {
			n, err := r.relayOrganiser(ctx, org, batch)
			total += n
			if err != nil {
				return total, err
			}
			if n < batch {
				break
			}
		}
	}
	return total, nil
}

func (r *Relay) relayOrganiser(ctx context.Context, org string, batch int) (int, error) {
	n := 0
	err := db.WithTx(ctx, r.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, "select pg_try_advisory_xact_lock($1)", RelayLockID).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return nil // another relay is publishing; it will take these too
		}
		rows, err := tx.Query(ctx, `select seq, id::text, topic, type, version, organiser_id::text, coalesce(event_id::text, ''), created_at, payload
			from sales.outbox where relayed_at is null order by seq limit $1 for update skip locked`, batch)
		if err != nil {
			return err
		}
		type item struct {
			seq   int64
			topic string
			env   Envelope
		}
		var items []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.seq, &it.env.ID, &it.topic, &it.env.Type, &it.env.Version, &it.env.OrganiserID, &it.env.EventID, &it.env.OccurredAt, &it.env.Payload); err != nil {
				rows.Close()
				return err
			}
			it.env.SaleID = it.env.EventID
			items = append(items, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		pipe := r.Redis.Pipeline()
		seqs := make([]int64, 0, len(items))
		for _, it := range items {
			b, _ := json.Marshal(it.env)
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(it.topic), MaxLen: StreamMaxLen, Approx: true, Values: map[string]any{"id": it.env.ID, "env": string(b)}})
			seqs = append(seqs, it.seq)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return err
		}
		if r.AfterPublish != nil {
			if err := r.AfterPublish(); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "update sales.outbox set relayed_at = clock_timestamp() where seq = any($1)", seqs); err != nil {
			return err
		}
		// Relayed rows are kept 7 days (D-12), purged at most once a minute per organiser.
		if r.purgeDue(org) {
			if _, err := tx.Exec(ctx, `delete from sales.outbox where seq in (select seq from sales.outbox where relayed_at < now() - interval '7 days' limit 1000)`); err != nil {
				return err
			}
		}
		n = len(items)
		relayed.Add(int64(n))
		return nil
	})
	return n, err
}

// Run relays every interval (200 ms by default) until ctx ends. The relay polls: no per-insert
// notification on the hot path (review M3).
func (r *Relay) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for ctx.Err() == nil {
		if _, err := r.RunOnce(ctx); err != nil && ctx.Err() == nil {
			r.logErr("relay: run", err)
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

func (r *Relay) logErr(msg string, err error) {
	if r.Log != nil {
		r.Log.Warn(msg, "error", err.Error())
	}
}
