package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
)

// DedupTTL is how long a consumer remembers the event ids it applied (longer than any resend).
const DedupTTL = 8 * 24 * time.Hour

// Consumer reads one topic in a consumer group (issuer, dashboard, webhooks), applies each event
// id once and acknowledges it afterwards: a crash before the acknowledgement re-delivers the
// event, and the id mark makes the repeat a no-op.
type Consumer struct {
	Redis  *redis.Client
	Topic  string
	Group  string
	Name   string
	Handle func(ctx context.Context, e Envelope) error
	// Organiser, when set, limits the consumer to one organiser's events (others are acknowledged
	// without being handled).
	Organiser string
	Log       *slog.Logger
	Block     time.Duration
	// Parallel handles up to this many entries of one read at once (default 1, in order). Only for
	// handlers that are safe in any order (step 7's issuer recomputes from the order's truth under
	// its row lock).
	Parallel int
	// Batch, when set, handles all new entries of one read at once (step 10's roll-up); on an error
	// each entry is handled on its own with Handle.
	Batch func(ctx context.Context, es []Envelope) error
	// MaxDeliveries is how often an entry is tried before it goes to the dead-letter stream and is
	// acknowledged (default 5), so one entry that always fails never blocks the pending list.
	MaxDeliveries int64
}

// ErrPermanent marks a handler error that retrying cannot fix: the entry is dead-lettered at once.
var ErrPermanent = errors.New("outbox: permanent")

var (
	deadLettered = metrics.NewCounter("eps_outbox_dead_lettered_total", "Stream entries given up after their tries (or a permanent error) and moved to the dead-letter stream.")
)

// DeadStreamKey is the dead-letter stream of a topic and group.
func DeadStreamKey(topic, group string) string {
	k, _ := redisx.PlatformKey("stream", "dead", topic, group)
	return k
}

func (c *Consumer) dedupKey(id string) string {
	k, _ := redisx.PlatformKey("dedup", c.Group, id)
	return k
}

// Ensure creates the group (from the start of the stream) if it does not exist.
func (c *Consumer) Ensure(ctx context.Context) error {
	err := c.Redis.XGroupCreateMkStream(ctx, StreamKey(c.Topic), c.Group, "0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

// Seen reports whether the group already applied an event id.
func (c *Consumer) Seen(ctx context.Context, id string) (bool, error) {
	n, err := c.Redis.Exists(ctx, c.dedupKey(id)).Result()
	return n > 0, err
}

// Apply handles one envelope unless its id was applied before; it returns whether it ran.
func (c *Consumer) Apply(ctx context.Context, e Envelope) (bool, error) {
	if c.Organiser != "" && e.OrganiserID != c.Organiser {
		return false, nil
	}
	seen, err := c.Seen(ctx, e.ID)
	if err != nil {
		return false, err
	}
	if seen {
		return false, nil
	}
	if err := c.Handle(ctx, e); err != nil {
		return false, err
	}
	return true, c.Redis.Set(ctx, c.dedupKey(e.ID), "1", DedupTTL).Err()
}

// ReadOnce reads up to count entries (first any this consumer left pending, then new ones),
// applies and acknowledges them. It returns how many were handled.
func (c *Consumer) ReadOnce(ctx context.Context, count int64) (int, error) {
	if count <= 0 {
		count = 100
	}
	handled := 0
	// Entries another consumer took and left unacknowledged for 30 s (it died) are taken over
	// (review D-j).
	if msgs, _, err := c.Redis.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: StreamKey(c.Topic), Group: c.Group, Consumer: c.Name, MinIdle: ClaimIdle, Start: "0-0", Count: count}).Result(); err == nil {
		handled += c.handleAll(ctx, StreamKey(c.Topic), msgs)
	}
	for _, start := range []string{"0", ">"} {
		block := time.Duration(-1)
		if start == ">" {
			block = c.Block
			if block <= 0 {
				block = -1
			}
		}
		res, err := c.Redis.XReadGroup(ctx, &redis.XReadGroupArgs{Group: c.Group, Consumer: c.Name, Streams: []string{StreamKey(c.Topic), start}, Count: count, Block: block}).Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return handled, err
		}
		for _, st := range res {
			handled += c.handleAll(ctx, st.Stream, st.Messages)
		}
	}
	return handled, nil
}

// handleAll handles entries in order, or Parallel at a time, or as one batch.
func (c *Consumer) handleAll(ctx context.Context, stream string, msgs []redis.XMessage) int {
	if c.Batch != nil && len(msgs) > 1 {
		if n, ok := c.handleBatch(ctx, stream, msgs); ok {
			return n
		}
	}
	if c.Parallel <= 1 || len(msgs) <= 1 {
		n := 0
		for _, m := range msgs {
			if c.handle(ctx, stream, m) {
				n++
			}
		}
		return n
	}
	var n atomic.Int64
	var wg sync.WaitGroup
	sem := make(chan struct{}, c.Parallel)
	for _, m := range msgs {
		sem <- struct{}{}
		wg.Add(1)
		go func(m redis.XMessage) {
			defer func() { <-sem; wg.Done() }()
			if c.handle(ctx, stream, m) {
				n.Add(1)
			}
		}(m)
	}
	wg.Wait()
	return int(n.Load())
}

// ClaimIdle is how long an unacknowledged entry waits before another consumer takes it.
const ClaimIdle = 30 * time.Second

func (c *Consumer) handle(ctx context.Context, stream string, m redis.XMessage) bool {
	raw, _ := m.Values["env"].(string)
	var e Envelope
	if json.Unmarshal([]byte(raw), &e) != nil {
		_ = c.Redis.XAck(ctx, stream, c.Group, m.ID).Err()
		return false
	}
	ran, err := c.Apply(ctx, e)
	if err != nil {
		if c.Log != nil {
			c.Log.Warn("consumer: handler failed", "group", c.Group, "type", e.Type, "error", err.Error())
		}
		if errors.Is(err, ErrPermanent) || c.tries(ctx, stream, m.ID) >= c.maxDeliveries() {
			c.deadLetter(ctx, stream, m, e, err)
		}
		return false // stays pending: retried later (unless dead-lettered)
	}
	_ = c.Redis.XAck(ctx, stream, c.Group, m.ID).Err()
	return ran
}

// Run consumes until ctx ends.
func (c *Consumer) Run(ctx context.Context) {
	if c.Block <= 0 {
		c.Block = time.Second
	}
	for ctx.Err() == nil {
		if err := c.Ensure(ctx); err != nil {
			time.Sleep(time.Second)
			continue
		}
		if _, err := c.ReadOnce(ctx, 100); err != nil && ctx.Err() == nil {
			if c.Log != nil {
				c.Log.Warn("consumer: read failed", "group", c.Group, "error", err.Error())
			}
			time.Sleep(time.Second)
		}
	}
}

func (c *Consumer) maxDeliveries() int64 {
	if c.MaxDeliveries > 0 {
		return c.MaxDeliveries
	}
	return 5
}

// tries is how often the group delivered an entry (XPENDING's delivery count).
func (c *Consumer) tries(ctx context.Context, stream, id string) int64 {
	p, err := c.Redis.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: c.Group, Start: id, End: id, Count: 1}).Result()
	if err != nil || len(p) == 0 {
		return 0
	}
	return p[0].RetryCount
}

// deadLetter moves an entry that keeps failing to the group's dead-letter stream (kept to 10,000)
// and acknowledges it, with a warning naming it.
func (c *Consumer) deadLetter(ctx context.Context, stream string, m redis.XMessage, e Envelope, cause error) {
	raw, _ := m.Values["env"].(string)
	_ = c.Redis.XAdd(ctx, &redis.XAddArgs{Stream: DeadStreamKey(c.Topic, c.Group), MaxLen: 10000, Approx: true,
		Values: map[string]any{"env": raw, "error": cause.Error(), "id": m.ID}}).Err()
	_ = c.Redis.XAck(ctx, stream, c.Group, m.ID).Err()
	deadLettered.Inc()
	if c.Log != nil {
		c.Log.Warn("consumer: entry dead-lettered", "group", c.Group, "type", e.Type, "event", e.ID, "organiser", e.OrganiserID, "error", cause.Error())
	}
}

// handleBatch handles the new entries of a read with Batch; false sends them through one by one.
func (c *Consumer) handleBatch(ctx context.Context, stream string, msgs []redis.XMessage) (int, bool) {
	var es []Envelope
	var ids []string
	for _, m := range msgs {
		raw, _ := m.Values["env"].(string)
		var e Envelope
		if json.Unmarshal([]byte(raw), &e) != nil || (c.Organiser != "" && e.OrganiserID != c.Organiser) {
			_ = c.Redis.XAck(ctx, stream, c.Group, m.ID).Err()
			continue
		}
		if seen, err := c.Seen(ctx, e.ID); err != nil {
			return 0, false
		} else if seen {
			_ = c.Redis.XAck(ctx, stream, c.Group, m.ID).Err()
			continue
		}
		es = append(es, e)
		ids = append(ids, m.ID)
	}
	if len(es) == 0 {
		return 0, true
	}
	if err := c.Batch(ctx, es); err != nil {
		if c.Log != nil {
			c.Log.Warn("consumer: batch failed, one by one", "group", c.Group, "entries", len(es), "error", err.Error())
		}
		return 0, false
	}
	pipe := c.Redis.Pipeline()
	for i, e := range es {
		pipe.Set(ctx, c.dedupKey(e.ID), "1", DedupTTL)
		pipe.XAck(ctx, stream, c.Group, ids[i])
	}
	_, _ = pipe.Exec(ctx)
	return len(es), true
}
