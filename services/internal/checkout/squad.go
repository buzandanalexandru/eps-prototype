package checkout

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Squad buy (step 8, design D1): a squad is N one-unit seat orders, each seat's unit one inventory
// hold for the squad's whole life (hold id = the seat's first order id). The seat's current order
// carries that hold; when a friend joins, a fresh order takes it over in one transaction (HandOverTx)
// and the stock never moves. These are the checkout's primitives for it; the squad package
// (internal/squad) keeps the squads themselves.

var squadLateRefunds = metrics.NewCounter("eps_squad_late_refunds_total", "Payments confirmed for a released squad spot, refunded.")

// LockSquadOfTx takes the row lock of an order's squad, if it has one, before the order's own (the
// one lock order: squad row, then order row; step 8 review D-a). An order's squad never changes.
func LockSquadOfTx(ctx context.Context, tx pgx.Tx, orderID string) error {
	var sq *string
	if err := tx.QueryRow(ctx, "select squad_id::text from sales.orders where id = $1", orderID).Scan(&sq); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if sq == nil {
		return nil
	}
	_, err := tx.Exec(ctx, "select 1 from sales.squads where id = $1 for update", *sq)
	return err
}

// squadTouchTx asks the squad sweep to look at a seat order's squad now (its seat was paid).
func squadTouchTx(ctx context.Context, tx pgx.Tx, o *Order) error {
	if o.SquadID == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `update sales.squads set check_at = now(), updated_at = now() where organiser_id = $1 and id = $2 and state in ('forming', 'active')`, o.OrganiserID, *o.SquadID)
	return err
}

// SeatOrderOfHold is the current order of the squad seat whose stock a hold carries ("" when the
// hold is not a squad seat's).
func (s *Service) SeatOrderOfHold(ctx context.Context, org, holdID string) (string, error) {
	var id string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select order_id::text from sales.squad_seats where organiser_id = $1 and hold_ref = $2`, org, holdID).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Ended is an order moved to an end state, with the hold that carried its stock.
type Ended struct {
	ID, EventID, HoldRef string
}

// CancelOrdersTx cancels held or payment-failed orders in tx (history, events, pending plans); the
// caller releases their holds after commit (ReleaseHolds).
func CancelOrdersTx(ctx context.Context, tx pgx.Tx, ids []string, reason string) ([]Ended, error) {
	list, err := endTx(ctx, tx, ids, Cancelled, reason, false)
	out := make([]Ended, len(list))
	for i, e := range list {
		out[i] = Ended(e)
	}
	return out, err
}

// ExpireOrdersTx expires the due orders among ids in tx (held or payment-failed past their
// deadline, and paying ones with no open attempt), like the sweeper does.
func ExpireOrdersTx(ctx context.Context, tx pgx.Tx, ids []string, reason string) ([]Ended, error) {
	list, err := endTx(ctx, tx, ids, Expired, reason, true)
	out := make([]Ended, len(list))
	for i, e := range list {
		out[i] = Ended(e)
	}
	return out, err
}

// ReleaseHolds gives ended orders' stock back (after their transaction committed).
func (s *Service) ReleaseHolds(ctx context.Context, org string, list []Ended) {
	byEvent := map[string][]string{}
	for _, e := range list {
		byEvent[e.EventID] = append(byEvent[e.EventID], e.HoldRef)
	}
	for ev, refs := range byEvent {
		if err := s.Inv.ReleaseMany(ctx, org, ev, refs); err != nil {
			s.log().Warn("release of squad seats failed", "event", ev, "error", err.Error())
		}
	}
}

// ExtendSeatsTx moves held or payment-failed seat orders' deadlines (and their base deadline, so a
// payment may run up to the attempt limit past it) to `deadline` in tx; the caller extends the
// inventory holds after commit (ExtendHolds).
func ExtendSeatsTx(ctx context.Context, tx pgx.Tx, ids []string, deadline time.Time) ([]Ended, error) {
	rows, err := tx.Query(ctx, `update sales.orders set hold_expires_at = $2, hold_base_expires_at = $2, updated_at = now()
		where id = any($1::uuid[]) and state in ('held', 'payment_failed') returning id::text, event_id::text, hold_ref`, ids, deadline)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ended
	for rows.Next() {
		var e Ended
		if err := rows.Scan(&e.ID, &e.EventID, &e.HoldRef); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ExtendHolds moves inventory holds to a deadline (after ExtendSeatsTx committed).
func (s *Service) ExtendHolds(ctx context.Context, org string, list []Ended, deadline time.Time) {
	for _, e := range list {
		if err := s.Inv.Extend(ctx, org, e.EventID, e.HoldRef, deadline); err != nil && !errors.Is(err, ErrNoHold) {
			s.log().Warn("squad hold extend failed", "order", e.ID, "error", err.Error())
		}
	}
}

// HandOverTx gives a seat's stock to a new order in tx: the old order (held or payment failed) is
// cancelled without releasing anything, its hold reference renamed so nothing releases the seat's
// hold through it, and `next` is recorded holding the same hold with the old order's deadlines.
// It reports false when the old order was no longer held or payment-failed (nothing changed).
func HandOverTx(ctx context.Context, tx pgx.Tx, oldID string, next *Order, reason string) (bool, error) {
	old, err := LoadTx(ctx, tx, oldID, true)
	if err != nil {
		return false, err
	}
	if old.State != Held && old.State != PaymentFailed {
		return false, nil
	}
	_, moved, err := Transition(ctx, tx, oldID, Cancelled, reason, ", hold_ref = o.hold_ref || '~' || left($4::text, 8)", next.ID)
	if err != nil || !moved {
		return false, err
	}
	if _, err := tx.Exec(ctx, `update sales.instalment_plans set state = 'cancelled' where order_id = $1 and state = 'pending'`, oldID); err != nil {
		return false, err
	}
	if err := emit(ctx, tx, old, "order.cancelled", map[string]any{"reason": "squad_handover"}); err != nil {
		return false, err
	}
	next.HoldRef = old.HoldRef
	next.HoldExpiresAt = old.HoldBaseExpiresAt
	next.HoldBaseExpiresAt = old.HoldBaseExpiresAt
	next.Draws = old.Draws
	next.Lines = old.Lines
	next.TotalMinor, next.FaceMinor, next.FanFeeMinor, next.OrganiserNetMinor = old.TotalMinor, old.FaceMinor, old.FanFeeMinor, old.OrganiserNetMinor
	next.SnapshotVersion, next.Currency, next.EventID, next.OrganiserID, next.SaleID, next.SquadID = old.SnapshotVersion, old.Currency, old.EventID, old.OrganiserID, old.SaleID, old.SquadID
	next.Rehearsal = old.Rehearsal
	if next.Answers == nil {
		next.Answers = map[string]any{}
	}
	if next.PayPlan == "" {
		next.PayPlan = "full"
	}
	return true, InsertOrderTx(ctx, tx, next, reason)
}

// reopenSeatTx gives a squad seat whose order is being refunded (its payer was over their cap at
// payment) back to its squad inside tx: a placeholder order takes its hold over and the seat opens
// again. It reports false (the caller releases the unit) when the order is no seat's current order
// or the squad is no longer open. The squad row is already locked (LockSquadOfTx).
func reopenSeatTx(ctx context.Context, tx pgx.Tx, o *Order, now time.Time) (bool, error) {
	if o.SquadID == nil {
		return false, nil
	}
	var no int
	var state string
	var deadline time.Time
	err := tx.QueryRow(ctx, `select s.seat_no, q.state, q.deadline from sales.squad_seats s join sales.squads q on q.organiser_id = s.organiser_id and q.id = s.squad_id
		where s.squad_id = $1 and s.order_id = $2`, *o.SquadID, o.ID).Scan(&no, &state, &deadline)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if no == 1 || state != "active" || !now.Before(deadline) {
		return false, nil
	}
	ph := &Order{ID: uuid.NewString(), OrganiserID: o.OrganiserID, EventID: o.EventID, SnapshotVersion: o.SnapshotVersion, BuyerKind: "guest",
		BuyerID: "squad:" + *o.SquadID + ":" + strconv.Itoa(no), Locale: o.Locale, Currency: o.Currency, State: Held, TotalMinor: o.TotalMinor,
		FaceMinor: o.FaceMinor, FanFeeMinor: o.FanFeeMinor, OrganiserNetMinor: o.OrganiserNetMinor, Draws: o.Draws, HoldExpiresAt: deadline,
		HoldBaseExpiresAt: deadline, HoldRef: o.HoldRef, PayPlan: "full", Answers: map[string]any{}, CreatedAt: now, Lines: o.Lines, SaleID: o.SaleID, SquadID: o.SquadID}
	if _, err := tx.Exec(ctx, `update sales.orders set hold_ref = hold_ref || '~' || left($2::text, 8) where id = $1`, o.ID, ph.ID); err != nil {
		return false, err
	}
	if err := InsertOrderTx(ctx, tx, ph, "spot reopened: the payer was over their cap"); err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `update sales.squad_seats set order_id = $3, payer_id = null, lock_until = null, display_name = null, covered = false
		where squad_id = $1 and seat_no = $2`, *o.SquadID, no, ph.ID)
	return err == nil, err
}

// SquadUnit prices one unit of a ticket product for a squad from the live snapshot, like a
// checkout line (D-a: only the live version prices; hidden, add-on, unknown or out-of-sales
// products are refused), and returns the line, the pool instances it draws on and the product.
func (s *Service) SquadUnit(ctx context.Context, live *snapshot.Snapshot, productID, instance string) (Line, map[string]int64, *snapshot.Product, error) {
	p := live.Product(productID)
	if p == nil || !p.Visible || len(p.PriceSteps) == 0 || p.Type == "add_on" {
		return Line{}, nil, nil, apperr.New(http.StatusUnprocessableEntity, apperr.SquadInvalid, "A squad buys one ticket product on sale.", false).With("productId", productID)
	}
	if instance != "" && !instancePattern.MatchString(instance) {
		return Line{}, nil, nil, invalid("instance must be YYYY-MM-DD or YYYY-MM-DDTHH:MM")
	}
	now := s.now()
	if from, ok := parseTS(p.SalesFrom); ok && now.Before(from) {
		return Line{}, nil, nil, invalid("sales have not opened for a product").With("productId", productID)
	}
	if until, ok := parseTS(p.SalesUntil); ok && !now.Before(until) {
		return Line{}, nil, nil, invalid("sales have ended for a product").With("productId", productID)
	}
	insts, err := drawsOf(live, p, instance)
	if err != nil {
		return Line{}, nil, nil, invalid(err.Error()).With("productId", productID)
	}
	draws := map[string]int64{}
	for _, in := range insts {
		draws[in]++
	}
	sold := map[string]int64{}
	if ladderBySold(live) {
		if sold, err = s.ProductSold(ctx, live.OrganiserID, live.EventID); err != nil {
			return Line{}, nil, nil, err
		}
	}
	idx := snapshot.ActiveStep(p.PriceSteps, now, sold[productID])
	st := p.PriceSteps[idx]
	var inst *string
	if instance != "" {
		v := instance
		inst = &v
	}
	return Line{LineNo: 1, ProductID: productID, Name: p.Name, Qty: 1, Instance: inst, PriceStepIndex: idx,
		UnitAllInMinor: st.AllInMinor, UnitFaceMinor: st.FaceMinor, UnitFanFeeMinor: st.FanFeeMinor, UnitOrganiserNetMinor: st.OrganiserNetMinor}, draws, p, nil
}

// ReserveSeats takes one hold per seat (all or none): ErrShort's count of units taken before the
// first shortfall tells the caller how many are left. On any error nothing stays held.
func (s *Service) ReserveSeats(ctx context.Context, live *snapshot.Snapshot, holds []Hold) (taken int, err error) {
	caps := Capacities(live)
	for i, h := range holds {
		if err := s.reserve(ctx, h, caps); err != nil {
			for _, d := range holds[:i] {
				_, _ = s.Inv.Release(context.WithoutCancel(ctx), d.OrganiserID, d.EventID, d.ID)
			}
			var short *ErrShort
			if errors.As(err, &short) {
				soldOuts.Inc()
			}
			return i, err
		}
	}
	return len(holds), nil
}

// ReleaseSeatHolds gives back holds taken by ReserveSeats (the squad's records could not be written).
func (s *Service) ReleaseSeatHolds(ctx context.Context, holds []Hold) {
	for _, h := range holds {
		_, _ = s.Inv.Release(context.WithoutCancel(ctx), h.OrganiserID, h.EventID, h.ID)
	}
}

// SquadHoldDeadline is how long a new squad's seat orders wait for the leader: the leader's hold
// deadline plus the payment allowance (an attempt started in time may still succeed) and 5
// minutes for the squad to be activated.
func SquadHoldDeadline(leader time.Time) time.Time {
	return leader.Add(AttemptLimit + HoldGrace + 5*time.Minute)
}

// TicketsOf is the buyer's tickets for an event (held or bought, with the unpaid seats of squads
// they lead): step 4's per-account count, for squads on events without sale moments.
func (s *Service) TicketsOf(ctx context.Context, org, eventID, buyer string, live *snapshot.Snapshot) (int, error) {
	return s.ticketsOf(ctx, org, eventID, buyer, live)
}

// LiveOrderOf is the buyer's live order for an event ("" when none).
func (s *Service) LiveOrderOf(ctx context.Context, org, eventID, buyer string) (string, error) {
	return s.liveOrderOf(ctx, org, eventID, buyer)
}
