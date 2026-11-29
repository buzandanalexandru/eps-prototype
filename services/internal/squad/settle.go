package squad

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
)

// recheck is how often an unresolved squad (a payment in flight at the deadline, or the leader's)
// is looked at again.
const recheck = 5 * time.Second

// after is what Settle does once its transaction committed (Redis and inventory work).
type after struct {
	release  []checkout.Ended
	extend   []checkout.Ended
	deadline time.Time
	// Leader cap entries: dropped (seat paid, released or squad ended) and extended (activation).
	dropEntries   []string
	extendEntries []string
	leaderIDs     []string
	ended         string
	event         string
}

// Settle brings a squad up to date with its seat orders (design D2, D5), under the squad's row
// lock: a forming squad becomes active when the leader's own order is paid (the seats then hold
// until the squad deadline) or expires with every unit released when the leader's order ended;
// an active squad records seats paid and released, gives back unpaid seats at the deadline (a
// payment already in progress keeps its seat until it resolves, at most the attempt limit), and
// ends complete (every seat paid) or closed (some released). Idempotent: every step is decided
// from the orders' truth, and every event is written once.
func (s *Service) Settle(ctx context.Context, org, id string) error {
	return s.settle(ctx, org, id, false)
}

// settle is Settle; skipLocked (the sweep) passes over a squad another transaction is settling.
func (s *Service) settle(ctx context.Context, org, id string, skipLocked bool) error {
	var a after
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if skipLocked {
			var x int
			err := tx.QueryRow(ctx, "select 1 from sales.squads where id = $1 for update skip locked", id).Scan(&x)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // being settled elsewhere (review D-g)
			}
			if err != nil {
				return err
			}
		}
		sq, err := loadTx(ctx, tx, id, true)
		if err != nil {
			return err
		}
		a = after{}
		return s.settleTx(ctx, tx, sq, &a)
	})
	if err != nil {
		return err
	}
	s.afterSettle(ctx, org, id, &a)
	return nil
}

func (s *Service) settleTx(ctx context.Context, tx pgx.Tx, sq *Squad, a *after) error {
	now := s.now()
	leader := sq.seat(1)
	if leader == nil {
		return nil
	}
	a.event = sq.EventID
	if o, err := checkout.LoadTx(ctx, tx, leader.OrderID, false); err == nil && o.CapIdentity != nil {
		a.leaderIDs = strings.Split(*o.CapIdentity, ",")
	}
	switch sq.State {
	case Forming:
		switch {
		case leader.paid():
			deadline := now.Add(time.Duration(sq.WindowMinutes) * time.Minute).Truncate(time.Millisecond)
			var ids []string
			for _, st := range sq.Seats[1:] {
				ids = append(ids, st.OrderID)
			}
			ext, err := checkout.ExtendSeatsTx(ctx, tx, ids, deadline)
			if err != nil {
				return err
			}
			a.extend, a.deadline = ext, deadline
			// Only seats still held move their cap entries (review D-b): a seat released while forming
			// must not count against the leader again.
			for _, e := range ext {
				a.extendEntries = append(a.extendEntries, e.HoldRef)
			}
			if _, err := tx.Exec(ctx, `update sales.squads set state = 'active', deadline = $2, check_at = $2, activated_at = now(), updated_at = now() where id = $1`, sq.ID, deadline); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update sales.squad_seats set paid_at = now() where squad_id = $1 and seat_no = 1 and paid_at is null`, sq.ID); err != nil {
				return err
			}
			sq.State, sq.Deadline = Active, deadline
			seatsPaid.Inc()
			s.log().Info("squad active", "squad", sq.ID, "size", sq.Size, "deadline", deadline)
			if err := emitTx(ctx, tx, sq, "squad.seat_paid", map[string]any{"seatNo": 1, "deadline": deadline}); err != nil {
				return err
			}
			// Seats may already be resolved (a seat order lost before activation): settle the rest.
			return s.settleActiveTx(ctx, tx, sq, a, now)
		case leader.OrderState == checkout.Expired || leader.OrderState == checkout.Cancelled || leader.OrderState == checkout.Refunded:
			return s.expireFormingTx(ctx, tx, sq, a)
		default:
			next := leader.OrderHold
			if leader.OrderState == checkout.Paying || !next.After(now) {
				next = now.Add(recheck)
			}
			_, err := tx.Exec(ctx, `update sales.squads set check_at = $2 where id = $1`, sq.ID, next)
			return err
		}
	case Active:
		return s.settleActiveTx(ctx, tx, sq, a, now)
	}
	return nil
}

// expireFormingTx ends a squad whose leader never paid: every seat order is cancelled and its unit
// released.
func (s *Service) expireFormingTx(ctx context.Context, tx pgx.Tx, sq *Squad, a *after) error {
	var ids []string
	for _, st := range sq.Seats {
		if st.live() {
			ids = append(ids, st.OrderID)
		}
		a.dropEntries = append(a.dropEntries, st.HoldRef)
	}
	list, err := checkout.CancelOrdersTx(ctx, tx, ids, "squad expired: the leader did not pay")
	if err != nil {
		return err
	}
	a.release = append(a.release, list...)
	if _, err := tx.Exec(ctx, `update sales.squad_seats set released_at = now() where squad_id = $1 and released_at is null and paid_at is null`, sq.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update sales.squads set state = 'expired', ended_at = now(), updated_at = now() where id = $1`, sq.ID); err != nil {
		return err
	}
	sq.State = Expired
	seatsReleased.Add(int64(len(sq.Seats)))
	s.log().Info("squad expired: the leader did not pay", "squad", sq.ID, "released", len(sq.Seats))
	a.ended = Expired
	return emitTx(ctx, tx, sq, "squad.expired", map[string]any{"released": len(sq.Seats), "reason": "leader_unpaid"})
}

func (s *Service) settleActiveTx(ctx context.Context, tx pgx.Tx, sq *Squad, a *after, now time.Time) error {
	// Seats paid since the last look: one squad.seat_paid each.
	for _, st := range sq.Seats {
		if st.No == 1 || !st.paid() || st.PaidAt != nil {
			continue
		}
		tag, err := tx.Exec(ctx, `update sales.squad_seats set paid_at = now() where squad_id = $1 and seat_no = $2 and paid_at is null`, sq.ID, st.No)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			t := now
			st.PaidAt = &t
			seatsPaid.Inc()
			a.dropEntries = append(a.dropEntries, st.HoldRef)
			if err := emitTx(ctx, tx, sq, "squad.seat_paid", map[string]any{"seatNo": st.No, "covered": st.Covered}); err != nil {
				return err
			}
		}
	}
	// At the deadline, unpaid seats go back to stock (a payment in progress keeps its seat).
	if !now.Before(sq.Deadline) {
		var due []string
		for _, st := range sq.Seats {
			if st.OrderState == checkout.Held || st.OrderState == checkout.PaymentFailed {
				due = append(due, st.OrderID)
			}
		}
		if len(due) > 0 {
			list, err := checkout.ExpireOrdersTx(ctx, tx, due, "squad deadline passed")
			if err != nil {
				return err
			}
			a.release = append(a.release, list...)
			gone := map[string]bool{}
			for _, e := range list {
				gone[e.ID] = true
			}
			for _, st := range sq.Seats {
				if gone[st.OrderID] {
					st.OrderState = checkout.Expired
				}
			}
		}
	}
	live, released := 0, 0
	for _, st := range sq.Seats {
		switch {
		case st.live():
			live++
		case !st.paid():
			released++
			if st.ReleasedAt == nil {
				if _, err := tx.Exec(ctx, `update sales.squad_seats set released_at = now() where squad_id = $1 and seat_no = $2 and released_at is null`, sq.ID, st.No); err != nil {
					return err
				}
				t := now
				st.ReleasedAt = &t
				seatsReleased.Inc()
				a.dropEntries = append(a.dropEntries, st.HoldRef)
			}
		}
	}
	if live > 0 {
		next := sq.Deadline
		if !now.Before(next) {
			next = now.Add(recheck)
		}
		_, err := tx.Exec(ctx, `update sales.squads set check_at = $2 where id = $1`, sq.ID, next)
		return err
	}
	state, typ := Complete, "squad.completed"
	if released > 0 {
		state, typ = Closed, "squad.expired"
	}
	if _, err := tx.Exec(ctx, `update sales.squads set state = $2, ended_at = now(), updated_at = now() where id = $1`, sq.ID, state); err != nil {
		return err
	}
	sq.State = state
	a.ended = state
	s.log().Info("squad ended", "squad", sq.ID, "state", state, "paid", sq.paidCount(), "released", released)
	for _, st := range sq.Seats {
		a.dropEntries = append(a.dropEntries, st.HoldRef)
	}
	return emitTx(ctx, tx, sq, typ, map[string]any{"released": released})
}

// afterSettle does the Redis and inventory work of a committed settle.
func (s *Service) afterSettle(ctx context.Context, org, id string, a *after) {
	ctx = context.WithoutCancel(ctx)
	if len(a.release) > 0 {
		s.Checkout.ReleaseHolds(ctx, org, a.release)
	}
	if len(a.extend) > 0 {
		s.Checkout.ExtendHolds(ctx, org, a.extend, a.deadline)
	}
	if a.ended != "" {
		ended(a.ended).Inc()
	}
	if s.Caps == nil || len(a.leaderIDs) == 0 {
		return
	}
	ev := a.event
	until := a.deadline.Add(checkout.AttemptLimit + checkout.HoldGrace)
	for _, ident := range a.leaderIDs {
		// The seats keep counting against the leader until the squad deadline (they were counted
		// at creation; the extension only moves their end). Drops come after (review D-b), so a seat
		// both extended and resolved in one settle ends without an entry.
		for _, e := range a.extendEntries {
			if _, _, err := s.Caps.Hold(ctx, org, ev, ident, e, 1, 1<<30, 0, until); err != nil {
				s.log().Warn("squad: leader cap entry not extended", "squad", id, "error", err.Error())
			}
		}
		for _, e := range a.dropEntries {
			_ = s.Caps.Drop(ctx, org, ev, ident, e)
		}
	}
}

// SettleOrder settles the squad of a seat order (after its payment; the core calls it at once).
func (s *Service) SettleOrder(ctx context.Context, o *checkout.Order) {
	if o == nil || o.SquadID == nil {
		return
	}
	if err := s.Settle(ctx, o.OrganiserID, *o.SquadID); err != nil {
		s.log().Warn("squad settle after payment failed", "squad", *o.SquadID, "error", err.Error())
	}
}

var (
	sweepRounds  = metrics.NewCounter("eps_squad_sweeps_total", "Squad sweep rounds.")
	openForming  int64
	openActive   int64
	openGaugesMu sync.Mutex
)

// RegisterGauges registers the open-squad gauges; the worker calls it (its sweep keeps them
// current), so the core never reports a stale zero (review D-g).
func RegisterGauges() {
	metrics.NewGauge("eps_squads_forming", func() float64 { openGaugesMu.Lock(); defer openGaugesMu.Unlock(); return float64(openForming) })
	metrics.NewGauge("eps_squads_active", func() float64 { openGaugesMu.Lock(); defer openGaugesMu.Unlock(); return float64(openActive) })
}

// Sweeper is the worker's backstop (design D5): every interval it settles squads whose check time
// came (a seat paid, a deadline passed), at most 200 a round, 4 at once.
type Sweeper struct {
	Svc *Service
	Log *slog.Logger
}

// RunOnce settles the due squads and returns how many it looked at.
func (w *Sweeper) RunOnce(ctx context.Context) (int, error) {
	type ref struct{ org, id string }
	var due []ref
	err := db.WithTx(ctx, w.Svc.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select organiser_id::text, squad_id::text from sales.squads_due(200)")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r ref
			if err := rows.Scan(&r.org, &r.id); err != nil {
				return err
			}
			due = append(due, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		var f, a int64
		if err := tx.QueryRow(ctx, "select forming, active from sales.squads_open()").Scan(&f, &a); err == nil {
			openGaugesMu.Lock()
			openForming, openActive = f, a
			openGaugesMu.Unlock()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	sweepRounds.Inc()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, r := range due {
		wg.Add(1)
		sem <- struct{}{}
		go func(r ref) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := w.Svc.settle(ctx, r.org, r.id, true); err != nil && w.Log != nil && ctx.Err() == nil {
				w.Log.Warn("squad sweep: settle failed", "squad", r.id, "error", err.Error())
			}
		}(r)
	}
	wg.Wait()
	return len(due), nil
}

// Run sweeps every interval until ctx ends.
func (w *Sweeper) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := w.RunOnce(ctx); err != nil && w.Log != nil && ctx.Err() == nil {
			w.Log.Warn("squad sweep failed", "error", err.Error())
		}
	}
}
