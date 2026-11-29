package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// AttemptLimit is how long a payment attempt may stay unresolved (D-1); while an attempt is open
// the hold lasts at least this long plus HoldGrace from the payment's start, and never more than
// the hold's own deadline plus both (review M1: extensions are capped).
const (
	AttemptLimit = 120 * time.Second
	HoldGrace    = 30 * time.Second
)

var soldOuts = metrics.NewCounter("eps_holds_sold_out_total", "Holds refused because an instance had no room.")

// Cancel cancels a held or payment-failed order and frees its stock at once.
func (s *Service) Cancel(ctx context.Context, o *Order) (*Order, error) {
	if o.State != Held && o.State != PaymentFailed {
		return nil, stateProblem(o.State)
	}
	var ended *ended
	err := db.WithTx(ctx, s.Pool, db.RoleCore, o.OrganiserID, func(tx pgx.Tx) error {
		list, err := endTx(ctx, tx, []string{o.ID}, Cancelled, "cancelled by the fan", false)
		if err == nil && len(list) == 1 {
			ended = &list[0]
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if ended == nil {
		cur, _ := s.GetIn(ctx, o.OrganiserID, o.ID)
		if cur != nil {
			return nil, stateProblem(cur.State)
		}
		return nil, notFound()
	}
	// Postgres first, then the stock (review M2): a payment that locked the order first wins.
	if _, err := s.Inv.Release(ctx, o.OrganiserID, ended.EventID, ended.HoldRef); err != nil {
		s.log().Warn("release after cancel failed", "order", o.ID, "error", err.Error())
	}
	if s.Ended != nil && o.SaleID != nil {
		s.Ended(context.WithoutCancel(ctx), o, "revoked")
	}
	return s.GetIn(ctx, o.OrganiserID, o.ID)
}

// Expire ends one hold whose deadline passed (the sweeper works in batches, see Sweeper).
func (s *Service) Expire(ctx context.Context, org, orderID string) (*Order, error) {
	if _, err := s.ExpireBatch(ctx, org, []string{orderID}); err != nil {
		return nil, err
	}
	return s.GetIn(ctx, org, orderID)
}

type ended struct {
	ID, EventID, HoldRef string
}

// endTx moves orders to `to` in one statement: held or payment-failed ones, and for expiry also
// paying ones whose deadline passed with no open attempt. Expiry checks the deadline in the same
// statement, so an order whose payment started meanwhile is left alone. It writes the history,
// the events and cancels pending plans; it returns what it moved.
func endTx(ctx context.Context, tx pgx.Tx, ids []string, to, reason string, deadlineOnly bool) ([]ended, error) {
	cond := "o.state in ('held', 'payment_failed')"
	if deadlineOnly {
		cond = `o.hold_expires_at <= now() and (o.state in ('held', 'payment_failed') or (o.state = 'paying' and not exists
			(select 1 from sales.payment_attempts a where a.order_id = o.id and a.state in ('created', 'submitted', 'challenge_required', 'unknown'))))`
	}
	rows, err := tx.Query(ctx, `with old as (select id, state from sales.orders o where id = any($1::uuid[]) and `+cond+` for update)
		update sales.orders o set state = $2, updated_at = now() from old where o.id = old.id
		returning o.id::text, o.event_id::text, o.hold_ref, old.state, o.snapshot_version, o.total_minor, o.currency, o.rehearsal, o.kind`, ids, to)
	if err != nil {
		return nil, err
	}
	var out []ended
	type ev struct {
		id, event, prev, cur string
		v                    int
		total                int64
		sim                  bool
		kind                 string
	}
	var evs []ev
	for rows.Next() {
		var e ended
		var x ev
		if err := rows.Scan(&e.ID, &e.EventID, &e.HoldRef, &x.prev, &x.v, &x.total, &x.cur, &x.sim, &x.kind); err != nil {
			rows.Close()
			return nil, err
		}
		x.id, x.event = e.ID, e.EventID
		out = append(out, e)
		evs = append(evs, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	moved := make([]string, len(out))
	prev := make([]string, len(out))
	payloads := make([]string, len(out))
	events := make([]string, len(out))
	for i, x := range evs {
		moved[i], prev[i], events[i] = x.id, x.prev, x.event
		b, _ := json.Marshal(map[string]any{"orderId": x.id, "eventId": x.event, "snapshotVersion": x.v, "totalMinor": x.total, "currency": x.cur, "kind": x.kind, "simulated": x.sim})
		payloads[i] = string(b)
	}
	if _, err := tx.Exec(ctx, `insert into sales.order_history (organiser_id, order_id, from_state, to_state, reason)
		select o.organiser_id, o.id, p.prev, $3, $4 from unnest($1::uuid[], $2::text[]) as p(id, prev) join sales.orders o on o.id = p.id`, moved, prev, to, reason); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `insert into sales.outbox (organiser_id, event_id, topic, type, payload)
		select o.organiser_id, p.event::uuid, 'orders', $4, p.payload::jsonb from unnest($1::uuid[], $2::text[], $3::text[]) as p(id, event, payload) join sales.orders o on o.id = p.id`,
		moved, events, payloads, "order."+to); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update sales.instalment_plans set state = 'cancelled' where order_id = any($1::uuid[]) and state = 'pending'`, moved); err != nil {
		return nil, err
	}
	return out, nil
}

// ExpireBatch expires the organiser's due orders among ids in one transaction, then releases
// their stock in one inventory step per event. It returns how many expired.
func (s *Service) ExpireBatch(ctx context.Context, org string, ids []string) (int, error) {
	var list []ended
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		list, err = endTx(ctx, tx, ids, Expired, "hold deadline passed", true)
		return err
	})
	if err != nil {
		return 0, err
	}
	byEvent := map[string][]string{}
	for _, e := range list {
		byEvent[e.EventID] = append(byEvent[e.EventID], e.HoldRef)
	}
	for ev, refs := range byEvent {
		if err := s.Inv.ReleaseMany(ctx, org, ev, refs); err != nil {
			s.log().Warn("release after expiry failed", "event", ev, "error", err.Error())
		}
	}
	return len(list), nil
}

// BeginPayingTx moves a held or payment-failed order to paying inside the caller's transaction
// (which also records the payment attempt). The hold lasts at least the attempt's limit plus
// HoldGrace, capped at the hold's own deadline plus both. A payment in full resets the order's
// plan and cancels a pending plan (review D-b). It returns the order as locked and the new hold
// deadline; the caller extends the inventory hold after commit.
func (s *Service) BeginPayingTx(ctx context.Context, tx pgx.Tx, orderID, plan string) (*Order, time.Time, error) {
	o, err := LoadTx(ctx, tx, orderID, true)
	if err != nil {
		return nil, time.Time{}, err
	}
	now := s.now()
	if o.State != Held && o.State != PaymentFailed {
		return o, time.Time{}, stateProblem(o.State)
	}
	if !o.HoldExpiresAt.After(now) || (o.SquadID != nil && !o.HoldBaseExpiresAt.After(now)) {
		// A squad seat past its squad's deadline takes no new payment (step 8 review corr L4): only
		// an attempt already in progress keeps its seat.
		return o, time.Time{}, apperr.New(http.StatusConflict, apperr.HoldExpired, "The hold ended and the tickets were released.", false)
	}
	deadline := o.HoldExpiresAt
	if min := now.Add(AttemptLimit + HoldGrace); deadline.Before(min) {
		deadline = min
	}
	if max := o.HoldBaseExpiresAt.Add(AttemptLimit + HoldGrace); deadline.After(max) {
		deadline = max
	}
	deadline = deadline.Truncate(time.Millisecond)
	_, moved, err := Transition(ctx, tx, orderID, Paying, "payment started", ", hold_expires_at = $4, last_error_code = null", deadline)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !moved {
		return o, time.Time{}, stateProblem(o.State)
	}
	if plan != "instalments" {
		if _, err := tx.Exec(ctx, `update sales.orders set pay_plan = 'full' where id = $1`, orderID); err != nil {
			return nil, time.Time{}, err
		}
		if _, err := tx.Exec(ctx, `update sales.instalment_plans set state = 'cancelled' where order_id = $1 and state = 'pending'`, orderID); err != nil {
			return nil, time.Time{}, err
		}
		o.PayPlan = "full"
	}
	o.State = Paying
	o.HoldExpiresAt = deadline
	return o, deadline, nil
}

// ExtendHold moves the inventory hold to the order's deadline (after BeginPayingTx commits).
func (s *Service) ExtendHold(ctx context.Context, o *Order, deadline time.Time) {
	if err := s.Inv.Extend(ctx, o.OrganiserID, o.EventID, o.HoldRef, deadline); err != nil && !errors.Is(err, ErrNoHold) {
		s.log().Warn("hold extend failed", "order", o.ID, "error", err.Error())
	}
}

// FailPayingTx moves a paying order to payment_failed inside tx. Its hold goes back to its own
// deadline, but leaves at least HoldGrace to try again, within the extension cap (review M1).
func (s *Service) FailPayingTx(ctx context.Context, tx pgx.Tx, orderID, code string) error {
	_, _, err := Transition(ctx, tx, orderID, PaymentFailed, "payment failed: "+code,
		`, last_error_code = $4, hold_expires_at = least(o.hold_base_expires_at + $5::interval, greatest(o.hold_base_expires_at, now() + $6::interval))`,
		code, secs(AttemptLimit+HoldGrace), secs(HoldGrace))
	return err
}

// Outcome is what happened to an order when its payment succeeded.
type Outcome struct {
	Paid        bool // the order is paid (now or already)
	AlreadyPaid bool // it was paid before this success (a duplicate)
	Refund      bool // its stock could not be kept: the payment must be refunded (order refunded)
	Order       *Order
}

// capsFor is the live snapshot's capacity for each instance an order draws on. An instance the
// live version no longer has (or an event off sale) is not capped (review L2): an in-flight
// payment is still completed.
func (s *Service) capsFor(ctx context.Context, eventID string, draws map[string]int64) (map[string]int64, error) {
	out := map[string]int64{}
	live, err := preloaded(ctx, eventID)
	if live == nil && err == nil {
		live, err = s.Snaps.Load(ctx, eventID)
	}
	if err != nil && !errors.Is(err, snapshot.ErrNotFound) {
		return nil, err
	}
	var caps map[string]int64
	if live != nil {
		caps = Capacities(live)
	}
	for k := range draws {
		if c, ok := caps[k]; ok {
			out[k] = c
		} else {
			out[k] = 1 << 50
		}
	}
	return out, nil
}

type liveKey struct{}

type liveSnap struct {
	event string
	snap  *snapshot.Snapshot
	err   error
}

// preloaded is the live snapshot loaded before a transaction began (Complete), so the load never
// needs a second connection while the transaction holds one (step 6: a pool-exhaustion deadlock
// under a simulated crowd, when many paid transactions waited on one snapshot load).
func preloaded(ctx context.Context, eventID string) (*snapshot.Snapshot, error) {
	if l, ok := ctx.Value(liveKey{}).(*liveSnap); ok && l.event == eventID {
		if l.snap == nil && l.err == nil {
			return nil, snapshot.ErrNotFound
		}
		return l.snap, l.err
	}
	return nil, nil
}

// eventOfOrder reads an order's event (a short transaction of its own).
func (s *Service) eventOfOrder(ctx context.Context, org, orderID string) (string, error) {
	var ev string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select event_id::text from sales.orders where id = $1", orderID).Scan(&ev)
	})
	return ev, err
}

// takeStock commits an order's stock: its own hold, or (when that hold ended) the same stock taken
// again under the deterministic re-hold <order>_r<ref>. It returns the hold that now carries it.
func (s *Service) takeStock(ctx context.Context, o *Order, ref string) (string, error) {
	caps, err := s.capsFor(ctx, o.EventID, o.Draws)
	if err != nil {
		return "", err
	}
	err = s.Inv.Commit(ctx, o.OrganiserID, o.EventID, o.HoldRef, caps)
	if errors.Is(err, ErrNotReady) {
		// The counters are not loaded (first use after an upgrade or a Redis loss): load them from
		// the orders, which carry this hold, and commit it (step 5 review D-a).
		if err := s.Rebuild(ctx, o.OrganiserID, o.EventID); err != nil {
			return "", err
		}
		err = s.Inv.Commit(ctx, o.OrganiserID, o.EventID, o.HoldRef, caps)
	}
	if !errors.Is(err, ErrNoHold) {
		return o.HoldRef, err
	}
	re := o.ID + "_r" + shortRef(ref)
	h := Hold{OrganiserID: o.OrganiserID, EventID: o.EventID, ID: re, Draws: o.Draws, Deadline: s.now().Add(time.Minute)}
	if err := s.reserve(ctx, h, caps); err != nil {
		return "", err
	}
	if err := s.Inv.Commit(ctx, o.OrganiserID, o.EventID, re, caps); err != nil {
		_, _ = s.Inv.Release(ctx, o.OrganiserID, o.EventID, re)
		return "", err
	}
	return re, nil
}

func secs(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + " seconds" }

func shortRef(ref string) string {
	out := make([]byte, 0, len(ref))
	for i := 0; i < len(ref) && len(out) < 36; i++ {
		c := ref[i]
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return "x"
	}
	return string(out)
}

// Complete is the success path of a provider payment: under the order's row lock (review H1) it
// commits the stock and marks the order paid, running also(tx) in the same transaction (the
// attempt's own state, the plan). A late success on an expired or cancelled order takes the same
// stock again under the deterministic re-hold <order>_r<ref> (ref: the attempt id) if it is still
// free; otherwise the order is marked refunded and Outcome.Refund asks the caller to refund.
func (s *Service) Complete(ctx context.Context, org, orderID, ref, reason string, also func(tx pgx.Tx, o *Order) error) (Outcome, error) {
	var out Outcome
	releaseRef, releaseEvent := "", ""
	// The live snapshot is loaded before the transaction (see preloaded).
	if ev, err := s.eventOfOrder(ctx, org, orderID); err == nil {
		snap, lerr := s.Snaps.Load(ctx, ev)
		if errors.Is(lerr, snapshot.ErrNotFound) {
			snap, lerr = nil, nil
		}
		ctx = context.WithValue(ctx, liveKey{}, &liveSnap{event: ev, snap: snap, err: lerr})
	}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if err := LockSquadOfTx(ctx, tx, orderID); err != nil {
			return err
		}
		o, err := LoadTx(ctx, tx, orderID, true)
		if err != nil {
			return err
		}
		releaseEvent = o.EventID
		switch o.State {
		case Paid, Issued:
			out = Outcome{Paid: true, AlreadyPaid: true}
			return nil
		case Refunded:
			out = Outcome{Refund: true}
			return nil
		case Expired, Cancelled:
			// Step 8 (squad buy, design D5): a seat that was released (or handed to someone else)
			// is never taken again by a late payment; the payment is refunded and no ticket issued.
			if o.SquadID != nil {
				_, moved, err := Transition(ctx, tx, orderID, Refunded, "paid after the squad spot was released", ", last_error_code = $4", apperr.SquadSpotGone)
				if err != nil {
					return err
				}
				if moved {
					if err := emit(ctx, tx, o, "order.refunded", map[string]any{"reason": apperr.SquadSpotGone}); err != nil {
						return err
					}
				}
				squadLateRefunds.Inc()
				out = Outcome{Refund: true}
				return nil
			}
		}
		// Step 10 review: a late payment that revives an expired or cancelled order takes its code's
		// use again, so a limited code is checked under its row lock first; over the limit, the
		// payment is refunded (its discount was for a use another fan has now).
		if (o.State == Expired || o.State == Cancelled) && o.CodeID != nil && !o.Rehearsal {
			var max *int
			var uses int
			if err := tx.QueryRow(ctx, "select max_uses, uses from sales.promo_codes where id = $1 for update", *o.CodeID).Scan(&max, &uses); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			} else if err == nil && max != nil && uses >= *max {
				_, moved, err := Transition(ctx, tx, orderID, Refunded, "paid after the hold ended; the code's uses were taken", ", last_error_code = $4", apperr.CodeUsedUp)
				if err != nil {
					return err
				}
				if moved {
					if err := emit(ctx, tx, o, "order.refunded", map[string]any{"reason": apperr.CodeUsedUp}); err != nil {
						return err
					}
				}
				out = Outcome{Refund: true}
				return nil
			}
		}
		// Step 5 (D-7): the cap per person is checked again on the record of truth.
		if over, err := capOverTx(ctx, tx, o); err != nil {
			return err
		} else if over {
			_, moved, err := Transition(ctx, tx, orderID, Refunded, "cap per person reached at payment", ", last_error_code = $4", apperr.CapReached)
			if err != nil {
				return err
			}
			if moved {
				if err := emit(ctx, tx, o, "order.refunded", map[string]any{"reason": apperr.CapReached}); err != nil {
					return err
				}
			}
			// Step 8 review D-b: a squad seat goes back to the squad (another friend may take it)
			// instead of releasing its unit, while the squad is still open.
			if reopened, err := reopenSeatTx(ctx, tx, o, s.now()); err != nil {
				return err
			} else if !reopened {
				releaseRef = o.HoldRef
			}
			out = Outcome{Refund: true}
			return nil
		}
		// Step 9: a resale or upgrade order checks that its ticket (and listing) can still change,
		// under their locks; when not, the payment is refunded and nothing else changes.
		sp := s.Specials[o.Kind]
		if o.Kind != "" && o.Kind != KindSale && sp == nil {
			return errors.New("checkout: no completion for orders of kind " + o.Kind)
		}
		if sp != nil {
			ok, code, err := sp.CheckTx(ctx, tx, o, ref)
			if err != nil {
				return err
			}
			if !ok {
				if o.State == Held {
					// A capture completes a held order directly (the waitlist): through paying, as
					// the transition table wants, so the refund below moves it.
					if _, _, err := Transition(ctx, tx, orderID, Paying, reason, ""); err != nil {
						return err
					}
				}
				_, moved, err := Transition(ctx, tx, orderID, Refunded, "paid, but the ticket could not change: "+code, ", last_error_code = $4", code)
				if err != nil {
					return err
				}
				if moved {
					if err := emit(ctx, tx, o, "order.refunded", map[string]any{"reason": code}); err != nil {
						return err
					}
				}
				if len(o.Draws) > 0 && (o.State == Held || o.State == PaymentFailed || o.State == Paying) {
					releaseRef = o.HoldRef
				}
				out = Outcome{Refund: true}
				return nil
			}
		}
		holdRef, err := o.HoldRef, error(nil)
		if len(o.Draws) > 0 {
			holdRef, err = s.takeStock(ctx, o, ref)
		}
		var short *ErrShort
		if errors.As(err, &short) || errors.Is(err, ErrNoHold) {
			soldOuts.Inc()
			_, moved, err := Transition(ctx, tx, orderID, Refunded, "paid after the hold ended; stock gone", ", last_error_code = $4", apperr.HoldExpired)
			if err != nil {
				return err
			}
			if moved {
				if err := emit(ctx, tx, o, "order.refunded", map[string]any{"reason": apperr.HoldExpired}); err != nil {
					return err
				}
			}
			out = Outcome{Refund: true}
			return nil
		}
		if err != nil {
			return err
		}
		if o.State == Held || o.State == PaymentFailed {
			if _, _, err := Transition(ctx, tx, orderID, Paying, reason, ""); err != nil {
				return err
			}
		}
		_, moved, err := Transition(ctx, tx, orderID, Paid, reason, ", paid_at = now(), hold_ref = $4, last_error_code = null", holdRef)
		if err != nil {
			return err
		}
		if !moved {
			return errors.New("checkout: order changed state during payment")
		}
		o.HoldRef = holdRef
		if also != nil {
			if err := also(tx, o); err != nil {
				return err
			}
		}
		out = Outcome{Paid: true}
		if err := capLedgerTx(ctx, tx, o); err != nil {
			return err
		}
		if err := squadTouchTx(ctx, tx, o); err != nil {
			return err
		}
		if err := emit(ctx, tx, o, "order.paid", map[string]any{"reason": reason}); err != nil {
			return err
		}
		if sp != nil {
			o.State = Paid
			return sp.ApplyTx(ctx, tx, o, ref)
		}
		return nil
	})
	if err != nil {
		return Outcome{}, err
	}
	if releaseRef != "" {
		_, _ = s.Inv.Release(ctx, org, releaseEvent, releaseRef)
	}
	out.Order, err = s.GetIn(ctx, org, orderID)
	if err == nil && out.Paid && !out.AlreadyPaid && out.Order != nil {
		CountPaid(out.Order)
		if sp := s.Specials[out.Order.Kind]; sp != nil {
			sp.After(context.WithoutCancel(ctx), out.Order)
		}
	}
	if err == nil && out.Paid && !out.AlreadyPaid && out.Order != nil && out.Order.SquadID != nil && s.SquadPaid != nil {
		s.SquadPaid(context.WithoutCancel(ctx), out.Order)
	}
	if err == nil && s.Ended != nil && out.Order != nil && out.Order.SaleID != nil {
		switch {
		case out.Paid && !out.AlreadyPaid:
			s.Ended(context.WithoutCancel(ctx), out.Order, "used")
		case out.Refund:
			s.Ended(context.WithoutCancel(ctx), out.Order, "revoked")
		}
	}
	return out, err
}

// MarkPaidTx marks a held or payment-failed order paid inside the caller's transaction without
// touching the stock (the wallet pays this way; CommitStock follows after commit, review M4).
func (s *Service) MarkPaidTx(ctx context.Context, tx pgx.Tx, orderID, reason string) (*Order, error) {
	if err := LockSquadOfTx(ctx, tx, orderID); err != nil {
		return nil, err
	}
	o, err := LoadTx(ctx, tx, orderID, true)
	if err != nil {
		return nil, err
	}
	if o.State != Held && o.State != PaymentFailed {
		return o, stateProblem(o.State)
	}
	if o.Kind != "" && o.Kind != KindSale {
		// Step 9: resale and upgrade orders complete only through Complete (their Special).
		return o, apperr.New(http.StatusUnprocessableEntity, apperr.PayMethod, "Pay this order by card, Apple Pay or Google Pay.", false)
	}
	if !o.HoldExpiresAt.After(s.now()) {
		return o, apperr.New(http.StatusConflict, apperr.HoldExpired, "The hold ended and the tickets were released.", false)
	}
	if over, err := capOverTx(ctx, tx, o); err != nil {
		return nil, err
	} else if over {
		return o, apperr.New(http.StatusUnprocessableEntity, apperr.CapReached, "You have reached the most tickets one person can buy for this event.", false).With("left", 0)
	}
	if err := capLedgerTx(ctx, tx, o); err != nil {
		return nil, err
	}
	if _, _, err := Transition(ctx, tx, orderID, Paying, reason, ""); err != nil {
		return nil, err
	}
	if _, moved, err := Transition(ctx, tx, orderID, Paid, reason, ", paid_at = now(), last_error_code = null"); err != nil || !moved {
		if err == nil {
			err = errors.New("checkout: order changed state during payment")
		}
		return nil, err
	}
	if err := squadTouchTx(ctx, tx, o); err != nil {
		return nil, err
	}
	if err := emit(ctx, tx, o, "order.paid", map[string]any{"reason": reason}); err != nil {
		return nil, err
	}
	o.State = Paid
	return o, nil // the caller counts it after its transaction committed (CountPaid)
}

// CountPaid counts a paid order and its tickets, once its transaction committed (step 6, D-5),
// labelled rehearsal or not (review: a rehearsal never inflates the real figures).
func CountPaid(o *Order) {
	if o.Kind != "" && o.Kind != KindSale {
		return // a resale or an upgrade sells no new ticket (step 9 counts them itself)
	}
	r := "false"
	if o.Rehearsal {
		r = "true"
	}
	metrics.NewCounter("eps_orders_paid_total", "Orders paid.", "rehearsal", r).Inc()
	n := 0
	for _, l := range o.Lines {
		n += l.Qty
	}
	metrics.NewCounter("eps_tickets_sold_total", "Tickets in paid orders.", "rehearsal", r).Add(int64(n))
}

// CommitStock commits a paid order's stock (after MarkPaidTx committed). The stock may be taken
// again under a re-hold if the order's hold ended meanwhile; the order then records it.
func (s *Service) CommitStock(ctx context.Context, o *Order, ref string) error {
	holdRef, err := s.takeStock(ctx, o, ref)
	if err != nil {
		var short *ErrShort
		if errors.As(err, &short) || errors.Is(err, ErrNoHold) {
			return apperr.New(http.StatusConflict, apperr.HoldSoldOut, "Not enough tickets left.", false)
		}
		return err
	}
	if holdRef == o.HoldRef {
		return nil
	}
	return db.WithTx(ctx, s.Pool, db.RoleCore, o.OrganiserID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.orders set hold_ref = $2 where id = $1", o.ID, holdRef)
		return err
	})
}

// RefundPaidTx undoes a paid order whose stock could not be committed (the wallet's compensation).
func RefundPaidTx(ctx context.Context, tx pgx.Tx, o *Order, code string) error {
	// The issuer may already have issued it (step 7 review, corr M5): back to paid first, recorded,
	// so the refund moves it and the issuer then cancels its tickets on order.refunded.
	if tag, err := tx.Exec(ctx, "update sales.orders set state = 'paid', updated_at = now() where id = $1 and state = 'issued'", o.ID); err != nil {
		return err
	} else if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `insert into sales.order_history (organiser_id, order_id, from_state, to_state, reason)
			select organiser_id, id, 'issued', 'paid', 'stock could not be committed: tickets to be cancelled' from sales.orders where id = $1`, o.ID); err != nil {
			return err
		}
	}
	_, moved, err := Transition(ctx, tx, o.ID, Refunded, "stock could not be committed", ", last_error_code = $4", code)
	if err != nil || !moved {
		return err
	}
	return emit(ctx, tx, o, "order.refunded", map[string]any{"reason": code})
}

// Issue marks a paid order issued (the stub issuer, driven by order.paid, until step 7).
func (s *Service) Issue(ctx context.Context, org, orderID string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		o, err := LoadTx(ctx, tx, orderID, true)
		if err != nil {
			return err
		}
		if !Issuable(o) {
			return nil // a rehearsal order stays paid: simulated fans get no tickets
		}
		_, moved, err := Transition(ctx, tx, orderID, Issued, "tickets issued (step 4 stub)", "")
		if err != nil || !moved {
			return err
		}
		return emit(ctx, tx, o, "order.issued", nil)
	})
}

// capOverTx reports whether paying this order would take its buyer above the sale's cap per
// person (step 5, D-7 and review D-g): for each identity the order counts under (an account and
// its verified email, or a guest's email), the paid tickets in the cap ledger, plus the tickets of
// the buyer's paid orders from before the event had sale moments (no ledger row).
func capOverTx(ctx context.Context, tx pgx.Tx, o *Order) (bool, error) {
	if o.CapIdentity == nil || o.CapPerPerson == nil || o.CapTickets == nil || *o.CapPerPerson <= 0 {
		return false, nil
	}
	have := 0
	for _, id := range strings.Split(*o.CapIdentity, ",") {
		var n int
		if err := tx.QueryRow(ctx, `select coalesce(sum(tickets), 0) from sales.cap_ledger where event_id = $1 and identity_hash = $2 and order_id <> $3`,
			o.EventID, id, o.ID).Scan(&n); err != nil {
			return false, err
		}
		have = max(have, n)
	}
	email := ""
	if o.BuyerEmail != nil {
		email = *o.BuyerEmail
	}
	legacy, err := LegacyTicketsTx(ctx, tx, o.EventID, o.BuyerID, email, o.ID)
	if err != nil {
		return false, err
	}
	return have+legacy+*o.CapTickets > *o.CapPerPerson, nil
}

// LegacyTicketsTx counts the units of a buyer's paid orders for an event that have no cap-ledger
// row (bought before the event had sale moments), by buyer id or email (review D-g).
func LegacyTicketsTx(ctx context.Context, tx pgx.Tx, eventID, buyerID, email, exclude string) (int, error) {
	var n int
	if exclude == "" {
		exclude = "00000000-0000-0000-0000-000000000000"
	}
	err := tx.QueryRow(ctx, `select coalesce(sum(l.qty), 0) from sales.order_lines l join sales.orders o on o.organiser_id = l.organiser_id and o.id = l.order_id
		where o.event_id = $1 and o.state in ('paid', 'issued') and o.id <> $4::uuid and (o.buyer_id = $2 or ($3 <> '' and o.buyer_email = $3)) and o.kind <> 'upgrade'
		and not exists (select 1 from sales.cap_ledger c where c.organiser_id = o.organiser_id and c.order_id = o.id)`, eventID, buyerID, strings.ToLower(strings.TrimSpace(email)), exclude).Scan(&n)
	return n, err
}

// LegacyTickets is LegacyTicketsTx in its own transaction.
func (s *Service) LegacyTickets(ctx context.Context, org, eventID, buyerID, email string) (int, error) {
	var n int
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		n, err = LegacyTicketsTx(ctx, tx, eventID, buyerID, email, "")
		return err
	})
	return n, err
}

// capLedgerTx records a paid order's tickets under each of its cap identities.
func capLedgerTx(ctx context.Context, tx pgx.Tx, o *Order) error {
	if o.CapIdentity == nil || o.CapTickets == nil {
		return nil
	}
	for _, id := range strings.Split(*o.CapIdentity, ",") {
		if _, err := tx.Exec(ctx, `insert into sales.cap_ledger (organiser_id, event_id, identity_hash, order_id, tickets) values ($1, $2, $3, $4, $5)
			on conflict (organiser_id, order_id, identity_hash) do nothing`, o.OrganiserID, o.EventID, id, o.ID, *o.CapTickets); err != nil {
			return err
		}
	}
	return nil
}

// LiveHoldRefs says which of these inventory holds an order of the event still carries as a live
// hold (step 5: the shard sweeper lapses the others).
func (s *Service) LiveHoldRefs(ctx context.Context, org, eventID string, refs []string) (map[string]bool, error) {
	out := map[string]bool{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select hold_ref from sales.orders where event_id = $1 and hold_ref = any($2) and state = any($3)`, eventID, refs, LiveStates)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err != nil {
				return err
			}
			out[r] = true
		}
		return rows.Err()
	})
	return out, err
}

// Issuable reports whether an order gets tickets: never a rehearsal order (step 6, review D-a). Step
// 7's real issuer must keep this rule (its tests call Issuable).
// Step 9: a resale or upgrade order changes an existing ticket (its Special) and issues none.
func Issuable(o *Order) bool { return o != nil && !o.Rehearsal && (o.Kind == "" || o.Kind == KindSale) }
