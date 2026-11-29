package squad

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func seatTaken() *apperr.Problem {
	return problem(http.StatusConflict, apperr.SquadSeatTaken, "Someone is paying for this spot.")
}

func squadEnded(state string) *apperr.Problem {
	return problem(http.StatusConflict, apperr.SquadEnded, "This squad is over.").With("state", state)
}

func notLeader() *apperr.Problem {
	return problem(http.StatusForbidden, apperr.SquadNotLeader, "Only the squad's leader can do this.")
}

func orderOpen(id string) *apperr.Problem {
	return problem(http.StatusConflict, apperr.SquadOrderOpen, "Finish or cancel your order in progress for this event first.").With("orderId", id)
}

// seatStateProblem explains why a seat cannot be joined now.
func seatStateProblem(status string) *apperr.Problem {
	switch status {
	case SeatJoined, SeatPaying:
		return seatTaken()
	case SeatPaid, SeatCovered, SeatClaimed:
		return problem(http.StatusConflict, apperr.SquadSeatPaid, "This spot is already paid.").With("status", status)
	}
	return problem(http.StatusConflict, apperr.SquadSpotGone, "This spot was released.").With("status", status)
}

// newSeatOrder is a fresh seat order for a person (the rest is copied from the seat's current
// order by HandOverTx).
func newSeatOrder(sq *Squad, b checkout.Buyer, gate *checkout.GateResult) *checkout.Order {
	o := &checkout.Order{ID: uuid.NewString(), BuyerKind: b.Kind, BuyerID: b.ID, Locale: sq.Locale, State: checkout.Held, PayPlan: "full", Answers: map[string]any{}, CreatedAt: time.Now()}
	if b.Kind == "account" && b.Email != "" {
		e := strings.ToLower(strings.TrimSpace(b.Email))
		o.BuyerEmail = &e
	}
	if gate != nil && gate.CapIdentity != "" {
		ci, cp, ct := gate.CapIdentity, gate.CapPerPerson, 1
		o.CapIdentity, o.CapPerPerson, o.CapTickets = &ci, &cp, &ct
	}
	if gate != nil {
		o.OTPRequired = gate.OTPRequired // a risky friend enters the one-time code (review D-d)
	}
	return o
}

// seatCap checks and takes a person's cap for one seat (design D4): with a sale moment, the
// on-sale engine's cap per person under the new order; without, step 4's per-account maximum.
func (s *Service) seatCap(ctx context.Context, sq *Squad, st *Seat, b checkout.Buyer, orderID string) (*checkout.GateResult, error) {
	live, err := s.Checkout.Snaps.Load(ctx, sq.EventID)
	if err != nil && !errors.Is(err, snapshot.ErrNotFound) {
		return nil, err
	}
	maxAcct := 0
	if live != nil && live.Rules.MaxPerAccount != nil {
		maxAcct = *live.Rules.MaxPerAccount
	}
	if st.OrderSale != nil && s.Seats != nil {
		g, err := s.Seats.BeforeSeat(ctx, checkout.GateHold{Buyer: b, Org: sq.OrganiserID, EventID: sq.EventID, OrderID: orderID, Tickets: 1, MaxPerAccount: maxAcct}, *st.OrderSale)
		if err != nil {
			return nil, err
		}
		if g != nil {
			if g.Taken != nil {
				if err := g.Taken(ctx, sq.Deadline.Add(checkout.AttemptLimit+checkout.HoldGrace)); err != nil {
					return nil, err
				}
			}
			return g, nil
		}
		// The sale moment was deleted: the snapshot's per-account maximum still applies (review D-b).
	}
	if maxAcct > 0 && live != nil {
		have, err := s.Checkout.TicketsOf(ctx, sq.OrganiserID, sq.EventID, b.ID, live)
		if err != nil {
			return nil, err
		}
		if have+1 > maxAcct {
			return nil, apperr.New(http.StatusUnprocessableEntity, apperr.CapReached, fmt.Sprintf("At most %d tickets per person for this event.", maxAcct), false).
				With("max", maxAcct).With("left", max(0, maxAcct-have))
		}
	}
	return nil, nil
}

func undoCap(ctx context.Context, g *checkout.GateResult) {
	if g != nil && g.Undo != nil {
		g.Undo(context.WithoutCancel(ctx))
	}
}

// Joined is the order a person pays a seat with.
type Joined struct {
	OrderID string `json:"orderId"`
	Squad   *View  `json:"squad"`
}

// Join binds the seat a link opens to the caller (design D3, D4): a fresh one-unit order at the
// squad's locked price takes the seat's held unit over, after the caller's own cap is checked. The
// caller then pays it through the normal checkout. Nobody else may join the seat while the
// caller's lock (10 minutes, capped at the deadline) is live or a payment is in progress; a
// declined payment leaves the seat open again. Joining twice returns the same order.
func (s *Service) Join(ctx context.Context, b checkout.Buyer, token, client, displayName string) (*Joined, error) {
	if b.ID == "" || b.Sim != nil {
		return nil, apperr.New(http.StatusUnauthorized, apperr.Forbidden, "A buyer is required.", false)
	}
	sq, no, err := s.byToken(ctx, token, client)
	if err != nil {
		return nil, err
	}
	if b.ID == sq.LeaderID {
		return nil, problem(http.StatusConflict, apperr.SquadOwnSeat, "You lead this squad: send this link to a friend, or cover the spot from your squad page.")
	}
	st := sq.seat(no)
	now := s.now()
	if st.OrderBuyer == b.ID && st.live() {
		// Coming back to one's own seat renews the time to pay while nobody else took it.
		if st.OrderState == checkout.Held && sq.State == Active && (st.LockUntil == nil || !st.LockUntil.After(now)) {
			lock := now.Add(JoinLock)
			if lock.After(sq.Deadline) {
				lock = sq.Deadline
			}
			_ = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `update sales.squad_seats set lock_until = $4 where squad_id = $1 and seat_no = $2 and order_id = $3`, sq.ID, no, st.OrderID, lock); err != nil {
					return err
				}
				return touchTx(ctx, tx, sq.ID)
			})
		}
		return &Joined{OrderID: st.OrderID, Squad: s.linkView(ctx, sq, no, b)}, nil
	}
	name, ok := cleanName(displayName)
	if !ok {
		return nil, invalid("Give a first name or initials of 1 to 40 characters.").With("field", "displayName")
	}
	if err := joinable(sq, st, now); err != nil {
		return nil, err
	}
	if id, err := s.Checkout.LiveOrderOf(ctx, sq.OrganiserID, sq.EventID, b.ID); err != nil {
		return nil, err
	} else if id != "" {
		return nil, orderOpen(id)
	}
	if !s.handoverAllowed(ctx, sq.ID, no) {
		return nil, handoverLimited()
	}
	orderID := uuid.NewString()
	g, err := s.seatCap(ctx, sq, st, b, orderID)
	if err != nil {
		return nil, err
	}
	next := newSeatOrder(sq, b, g)
	next.ID = orderID
	var old *checkout.Order
	err = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
		cur, err := loadTx(ctx, tx, sq.ID, true)
		if err != nil {
			return err
		}
		cst := cur.seat(no)
		if err := joinable(cur, cst, s.now()); err != nil {
			return err
		}
		if old, err = checkout.LoadTx(ctx, tx, cst.OrderID, false); err != nil {
			return err
		}
		moved, err := checkout.HandOverTx(ctx, tx, cst.OrderID, next, "joined the squad")
		if err != nil {
			return err
		}
		if !moved {
			return seatTaken()
		}
		lock := s.now().Add(JoinLock)
		if lock.After(cur.Deadline) {
			lock = cur.Deadline
		}
		if _, err := tx.Exec(ctx, `update sales.squad_seats set order_id = $3, payer_id = $4, lock_until = $5, display_name = $6, covered = false, last_joined_by = $4
			where squad_id = $1 and seat_no = $2`, sq.ID, no, next.ID, b.ID, lock, name); err != nil {
			return err
		}
		return touchTx(ctx, tx, sq.ID)
	})
	if err != nil {
		undoCap(ctx, g)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "orders_one_live_per_buyer" {
			other, _ := s.Checkout.LiveOrderOf(ctx, sq.OrganiserID, sq.EventID, b.ID)
			return nil, orderOpen(other)
		}
		return nil, err
	}
	seatsJoined.Inc()
	s.log().Info("squad seat joined", "squad", sq.ID, "seat", no)
	if old != nil && !isPlaceholder(old.BuyerID) {
		s.end(ctx, old, "revoked") // the previous friend's cap entry
	}
	v, err := s.LinkView(ctx, b, token, client)
	if err != nil {
		return nil, err
	}
	return &Joined{OrderID: next.ID, Squad: v}, nil
}

// joinable reports whether a person may take a seat now.
func joinable(sq *Squad, st *Seat, now time.Time) error {
	switch sq.State {
	case Forming:
		return problem(http.StatusConflict, apperr.SquadForming, "The squad starts once its leader has paid their share.")
	case Active:
	default:
		return squadEnded(sq.State)
	}
	if !now.Before(sq.Deadline) {
		return squadEnded(Expired)
	}
	if st == nil || st.No == 1 {
		return notFound()
	}
	if status := st.Status(sq, now); status != SeatOpen {
		return seatStateProblem(status)
	}
	return nil
}

// Leave gives a seat a friend joined back to the squad (the friend's "Cancel" on their seat
// order): the unit stays held for the squad and the link opens again.
// It reports false for an order it does not handle (the leader's own seat, or an order that is no
// longer a seat's current one): that order is cancelled the normal way.
func (s *Service) Leave(ctx context.Context, b checkout.Buyer, o *checkout.Order) (bool, error) {
	if o.SquadID == nil {
		return false, nil
	}
	var old *checkout.Order
	handled := true
	err := db.WithTx(ctx, s.Pool, db.RoleCore, o.OrganiserID, func(tx pgx.Tx) error {
		sq, err := loadTx(ctx, tx, *o.SquadID, true)
		if err != nil {
			return err
		}
		var st *Seat
		for _, x := range sq.Seats {
			if x.OrderID == o.ID {
				st = x
			}
		}
		if st == nil || st.No == 1 || st.OrderBuyer != b.ID {
			handled = false
			return nil
		}
		if st.OrderState != checkout.Held && st.OrderState != checkout.PaymentFailed {
			return seatStateProblem(st.Status(sq, s.now()))
		}
		if !s.handoverAllowed(ctx, sq.ID, st.No) {
			return handoverLimited()
		}
		if old, err = checkout.LoadTx(ctx, tx, st.OrderID, false); err != nil {
			return err
		}
		return s.unbindTx(ctx, tx, sq, st, "left the squad")
	})
	if err != nil || !handled {
		return false, err
	}
	s.end(ctx, old, "revoked")
	return true, nil
}

// unbindTx gives a seat to a fresh placeholder order (nobody joined), keeping its unit held.
func (s *Service) unbindTx(ctx context.Context, tx pgx.Tx, sq *Squad, st *Seat, reason string) error {
	next := &checkout.Order{ID: uuid.NewString(), BuyerKind: "guest", BuyerID: placeholder(sq.ID, st.No), Locale: sq.Locale, State: checkout.Held, PayPlan: "full", Answers: map[string]any{}, CreatedAt: s.now()}
	moved, err := checkout.HandOverTx(ctx, tx, st.OrderID, next, reason)
	if err != nil {
		return err
	}
	if !moved {
		return seatTaken()
	}
	if _, err = tx.Exec(ctx, `update sales.squad_seats set order_id = $3, payer_id = null, lock_until = null, display_name = null, covered = false where squad_id = $1 and seat_no = $2`, sq.ID, st.No, next.ID); err != nil {
		return err
	}
	return touchTx(ctx, tx, sq.ID)
}

// touchTx marks a squad changed (review D-f: polls answer "unchanged" until then).
func touchTx(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, "update sales.squads set updated_at = now() where id = $1", id)
	return err
}

// handoverAllowed limits how often one seat changes hands (review D-d): 8 times in 10 minutes.
func (s *Service) handoverAllowed(ctx context.Context, squadID string, no int) bool {
	if s.Redis == nil {
		return true
	}
	k, err := redisx.PlatformKey("rl", "squad-seat", squadID, fmt.Sprint(no), fmt.Sprint(s.now().Unix()/600))
	if err != nil {
		return true
	}
	n, err := s.Redis.Incr(ctx, k).Result()
	if err != nil {
		return true
	}
	_ = s.Redis.Expire(ctx, k, 11*time.Minute).Err()
	return n <= HandoversPer10Min
}

func handoverLimited() *apperr.Problem {
	return apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "This spot changed hands too often. Try again in a few minutes.", true)
}

// leaderSquad loads a squad for its leader inside tx (lock), or refuses.
func leaderSquadTx(ctx context.Context, tx pgx.Tx, id string, b checkout.Buyer, no int) (*Squad, *Seat, error) {
	sq, err := loadTx(ctx, tx, id, true)
	if err != nil {
		return nil, nil, err
	}
	if sq.LeaderID != b.ID {
		return nil, nil, notFound()
	}
	st := sq.seat(no)
	if st == nil || no == 1 {
		return nil, nil, notFound()
	}
	return sq, st, nil
}

func (s *Service) orgFor(ctx context.Context, id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", notFound()
	}
	org, err := s.organiserOf(ctx, id)
	if err != nil {
		return "", err
	}
	if org == "" {
		return "", notFound()
	}
	return org, nil
}

// ReplaceLink gives an unpaid seat a new link; the old one stops working at once (design D3). A
// friend who joined but is not paying is let go (the leader chose to send the spot elsewhere).
func (s *Service) ReplaceLink(ctx context.Context, b checkout.Buyer, id string, no int) (*View, error) {
	org, err := s.orgFor(ctx, id)
	if err != nil {
		return nil, err
	}
	var old *checkout.Order
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		sq, st, err := leaderSquadTx(ctx, tx, id, b, no)
		if err != nil {
			return err
		}
		if sq.State != Forming && sq.State != Active {
			return squadEnded(sq.State)
		}
		status := st.Status(sq, s.now())
		covered := status == SeatCovered // a covered, unclaimed seat's claim link can be replaced too (review D-c)
		if !covered && st.OrderState != checkout.Held && st.OrderState != checkout.PaymentFailed {
			return seatStateProblem(status)
		}
		if st.TokenVersion >= 1000 {
			return invalid("This spot's link was replaced too many times.")
		}
		if !covered && !isPlaceholder(st.OrderBuyer) {
			if old, err = checkout.LoadTx(ctx, tx, st.OrderID, false); err != nil {
				return err
			}
			if err := s.unbindTx(ctx, tx, sq, st, "link replaced by the leader"); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `update sales.squad_seats set token_version = token_version + 1, token_hash = $3,
			claim_requested_by = null, claim_requested_name = null, claim_requested_at = null, claim_requested_ids = null where squad_id = $1 and seat_no = $2`,
			id, no, hashToken(s.tokenFor(id, no, st.TokenVersion+1))); err != nil {
			return err
		}
		return touchTx(ctx, tx, id)
	})
	if err != nil {
		return nil, err
	}
	if old != nil {
		s.end(ctx, old, "revoked")
	}
	return s.View(ctx, b, id)
}

// Release gives an unpaid seat back to stock at once (design: the leader releases a friend who
// dropped out); its link then says the spot was released. A seat being paid is refused.
func (s *Service) Release(ctx context.Context, b checkout.Buyer, id string, no int) (*View, error) {
	org, err := s.orgFor(ctx, id)
	if err != nil {
		return nil, err
	}
	var list []checkout.Ended
	var hold string
	var old *checkout.Order
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		sq, st, err := leaderSquadTx(ctx, tx, id, b, no)
		if err != nil {
			return err
		}
		if sq.State != Forming && sq.State != Active {
			return squadEnded(sq.State)
		}
		if st.OrderState != checkout.Held && st.OrderState != checkout.PaymentFailed {
			return seatStateProblem(st.Status(sq, s.now()))
		}
		if old, err = checkout.LoadTx(ctx, tx, st.OrderID, false); err != nil {
			return err
		}
		list, err = checkout.CancelOrdersTx(ctx, tx, []string{st.OrderID}, "spot released by the squad's leader")
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return seatTaken()
		}
		hold = st.HoldRef
		if _, err = tx.Exec(ctx, `update sales.squad_seats set released_at = now(), lock_until = null where squad_id = $1 and seat_no = $2`, id, no); err != nil {
			return err
		}
		return touchTx(ctx, tx, id)
	})
	if err != nil {
		return nil, err
	}
	seatsReleased.Inc()
	s.log().Info("squad seat released by the leader", "squad", id, "seat", no)
	s.Checkout.ReleaseHolds(ctx, org, list)
	s.dropLeaderEntry(ctx, org, id, hold)
	if old != nil && !isPlaceholder(old.BuyerID) {
		s.end(ctx, old, "revoked")
	}
	if err := s.Settle(ctx, org, id); err != nil {
		s.log().Warn("squad settle after release failed", "squad", id, "error", err.Error())
	}
	return s.View(ctx, b, id)
}

// dropLeaderEntry removes the leader's cap entry of one seat.
func (s *Service) dropLeaderEntry(ctx context.Context, org, id, hold string) {
	if s.Caps == nil || hold == "" {
		return
	}
	var ev string
	var ident *string
	_ = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select q.event_id::text, o.cap_identity from sales.squads q join sales.squad_seats s on s.organiser_id = q.organiser_id and s.squad_id = q.id and s.seat_no = 1
			join sales.orders o on o.organiser_id = s.organiser_id and o.id = s.order_id where q.id = $1`, id).Scan(&ev, &ident)
	})
	if ident == nil {
		return
	}
	for _, x := range strings.Split(*ident, ",") {
		_ = s.Caps.Drop(context.WithoutCancel(ctx), org, ev, x, hold)
	}
}

// Cover lets the leader take over an unpaid seat to pay it themselves (design D6): a fresh order
// for the leader at the squad's price, paid through the normal checkout; its ticket goes to the
// leader and the seat's link becomes a claim link. A seat a friend joined (their lock live) or is
// paying is refused, so the friend and the leader can never both be charged for it.
func (s *Service) Cover(ctx context.Context, b checkout.Buyer, id string, no int) (*Joined, error) {
	org, err := s.orgFor(ctx, id)
	if err != nil {
		return nil, err
	}
	var sq *Squad
	if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		sq, _, err = leaderSquadTx(ctx, tx, id, b, no)
		return err
	}); err != nil {
		return nil, err
	}
	st := sq.seat(no)
	if st.Covered && st.OrderBuyer == b.ID && st.live() {
		return &Joined{OrderID: st.OrderID, Squad: s.view(ctx, sq, RoleLeader, b.ID)}, nil
	}
	if err := joinable(sq, st, s.now()); err != nil {
		return nil, err
	}
	if other, err := s.Checkout.LiveOrderOf(ctx, org, sq.EventID, b.ID); err != nil {
		return nil, err
	} else if other != "" {
		return nil, orderOpen(other)
	}
	if !s.handoverAllowed(ctx, sq.ID, no) {
		return nil, handoverLimited()
	}
	// The seat already counts against the leader (review D-b): its cap entry, keyed by the seat's
	// hold, stays until the seat is paid or released, so the cover takes no new entry (nothing to
	// undo if the cover is abandoned) and without sale moments the seat is not counted twice. The
	// cover order records the leader's cap identity, so the ledger counts it when paid.
	lead, err := s.Checkout.GetIn(ctx, org, sq.seat(1).OrderID)
	if err != nil {
		return nil, err
	}
	var g *checkout.GateResult
	if lead.CapIdentity != nil && lead.CapPerPerson != nil {
		g = &checkout.GateResult{CapIdentity: *lead.CapIdentity, CapPerPerson: *lead.CapPerPerson, CapTickets: 1}
	}
	next := newSeatOrder(sq, b, g)
	if lead.BuyerName != nil || lead.BuyerEmail != nil {
		// Review D-e: the leader's own contact details, already given for their share.
		next.BuyerName, next.BuyerEmail = lead.BuyerName, lead.BuyerEmail
		next.DetailsGiven = lead.BuyerName != nil && lead.BuyerEmail != nil
	}
	var old *checkout.Order
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		cur, cst, err := leaderSquadTx(ctx, tx, id, b, no)
		if err != nil {
			return err
		}
		if err := joinable(cur, cst, s.now()); err != nil {
			return err
		}
		if old, err = checkout.LoadTx(ctx, tx, cst.OrderID, false); err != nil {
			return err
		}
		moved, err := checkout.HandOverTx(ctx, tx, cst.OrderID, next, "covered by the squad's leader")
		if err != nil {
			return err
		}
		if !moved {
			return seatTaken()
		}
		lock := s.now().Add(JoinLock)
		if lock.After(cur.Deadline) {
			lock = cur.Deadline
		}
		// A fresh link for the seat, shown only to the leader (review D-c): the link a friend may
		// already have stops working, so a covered ticket goes only where the leader sends it.
		if cst.TokenVersion >= 1000 {
			return invalid("This spot's link was replaced too many times.")
		}
		if _, err = tx.Exec(ctx, `update sales.squad_seats set order_id = $3, payer_id = $4, lock_until = $5, display_name = null, covered = true,
			token_version = token_version + 1, token_hash = $6 where squad_id = $1 and seat_no = $2`,
			id, no, next.ID, b.ID, lock, hashToken(s.tokenFor(id, no, cst.TokenVersion+1))); err != nil {
			return err
		}
		return touchTx(ctx, tx, id)
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "orders_one_live_per_buyer" {
			other, _ := s.Checkout.LiveOrderOf(ctx, org, sq.EventID, b.ID)
			return nil, orderOpen(other)
		}
		return nil, err
	}
	seatsCovered.Inc()
	s.log().Info("squad seat covered by the leader", "squad", id, "seat", no)
	if old != nil && !isPlaceholder(old.BuyerID) {
		s.end(ctx, old, "revoked")
	}
	v, err := s.View(ctx, b, id)
	if err != nil {
		return nil, err
	}
	return &Joined{OrderID: next.ID, Squad: v}, nil
}

// Claimed is the answer to a claim: the link's view, and whether the leader must still confirm.
type Claimed struct {
	Squad   *View `json:"squad"`
	Pending bool  `json:"pending"`
}

// claimWindow refuses a claim after the product's personalisation deadline or the event's end.
func (s *Service) claimWindow(ctx context.Context, sq *Squad) (*snapshot.Snapshot, error) {
	snap := s.snapshotOf(ctx, sq)
	if snap == nil {
		return nil, nil
	}
	until, _ := time.Parse(time.RFC3339Nano, snap.Event.EndsAt)
	if p := snap.Product(sq.ProductID); p != nil && p.PersonaliseBy != nil {
		if t, err := time.Parse(time.RFC3339Nano, *p.PersonaliseBy); err == nil {
			until = t
		}
	}
	if !until.IsZero() && !s.now().Before(until) {
		return snap, problem(http.StatusConflict, apperr.SquadClaimNot, "The time to claim this ticket is over.").With("status", "closed")
	}
	return snap, nil
}

// Claim asks for the ticket the leader covered on this seat (design D6, review D-c). The friend
// who last took the seat before the leader covered it gets the ticket at once; anyone else with the
// link asks, and the leader gives it from the squad page ("Give it to …"). A claim needs a
// signed-in account (the ticket lives in their trip wallet) and works until the product's
// personalisation deadline, or the event's end, and never once the ticket was scanned in.
func (s *Service) Claim(ctx context.Context, b checkout.Buyer, token, client, displayName string) (*Claimed, error) {
	if b.ID == "" || b.Kind != "account" {
		return nil, apperr.New(http.StatusUnauthorized, apperr.SignInRequired, "Sign in to claim your ticket.", false)
	}
	sq, no, err := s.byToken(ctx, token, client)
	if err != nil {
		return nil, err
	}
	if b.ID == sq.LeaderID {
		return nil, problem(http.StatusConflict, apperr.SquadOwnSeat, "You lead this squad: send this link to the friend the ticket is for.")
	}
	st := sq.seat(no)
	if st.ClaimedBy != nil && *st.ClaimedBy == b.ID {
		return &Claimed{Squad: s.linkView(ctx, sq, no, b)}, nil
	}
	if status := st.Status(sq, s.now()); status != SeatCovered {
		return nil, problem(http.StatusConflict, apperr.SquadClaimNot, "There is no ticket to claim on this spot.").With("status", status)
	}
	if _, err := s.claimWindow(ctx, sq); err != nil {
		return nil, err
	}
	if st.LastJoinedBy != nil && *st.LastJoinedBy == b.ID {
		if err := s.transfer(ctx, sq, no, b.ID, s.identitiesOf(sq, b), b.Email); err != nil {
			return nil, err
		}
		return &Claimed{Squad: s.linkViewByToken(ctx, b, token, client)}, nil
	}
	name, ok := cleanName(displayName)
	if !ok {
		return nil, invalid("Give a first name or initials of 1 to 40 characters.").With("field", "displayName")
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
		cur, err := loadTx(ctx, tx, sq.ID, true)
		if err != nil {
			return err
		}
		if cur.seat(no).Status(cur, s.now()) != SeatCovered {
			return problem(http.StatusConflict, apperr.SquadClaimNot, "There is no ticket to claim on this spot.")
		}
		if _, err := tx.Exec(ctx, `update sales.squad_seats set claim_requested_by = $3, claim_requested_name = $4, claim_requested_at = now(), claim_requested_ids = $5
			where squad_id = $1 and seat_no = $2`, sq.ID, no, b.ID, name, strings.Join(s.identitiesOf(sq, b), ",")); err != nil {
			return err
		}
		return touchTx(ctx, tx, sq.ID)
	})
	if err != nil {
		return nil, err
	}
	s.log().Info("squad ticket asked for", "squad", sq.ID, "seat", no)
	return &Claimed{Squad: s.linkViewByToken(ctx, b, token, client), Pending: true}, nil
}

// Give hands a covered seat's ticket to the person who asked for it (the leader's confirmation).
func (s *Service) Give(ctx context.Context, b checkout.Buyer, id string, no int) (*View, error) {
	org, err := s.orgFor(ctx, id)
	if err != nil {
		return nil, err
	}
	var sq *Squad
	if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		sq, _, err = leaderSquadTx(ctx, tx, id, b, no)
		return err
	}); err != nil {
		return nil, err
	}
	st := sq.seat(no)
	if st.Status(sq, s.now()) != SeatCovered || st.ClaimRequestedBy == nil {
		return nil, problem(http.StatusConflict, apperr.SquadClaimNot, "Nobody asked for this ticket.")
	}
	if _, err := s.claimWindow(ctx, sq); err != nil {
		return nil, err
	}
	var ids []string
	if st.ClaimRequestedIDs != nil && *st.ClaimRequestedIDs != "" {
		ids = strings.Split(*st.ClaimRequestedIDs, ",")
	}
	if err := s.transfer(ctx, sq, no, *st.ClaimRequestedBy, ids, ""); err != nil {
		return nil, err
	}
	return s.View(ctx, b, id)
}

func (s *Service) identitiesOf(sq *Squad, b checkout.Buyer) []string {
	if s.Seats == nil {
		return nil
	}
	return s.Seats.IdentitiesOf(sq.OrganiserID, b)
}

func (s *Service) linkViewByToken(ctx context.Context, b checkout.Buyer, token, client string) *View {
	v, err := s.LinkView(ctx, b, token, client)
	if err != nil {
		return nil
	}
	return v
}

// transfer moves a covered seat's ticket to an account (design D6, review D-b, D-c): under the
// claimant's advisory lock and the squad's row lock, the claimant's cap is checked (the sale's cap
// per person when the seat's sale moment exists, else the snapshot's per-account maximum), a
// ticket already scanned in is refused, the ticket is reissued at a new generation with its name
// cleared, and the cap ledger rows move from the leader to the claimant.
func (s *Service) transfer(ctx context.Context, sq *Squad, no int, claimant string, ids []string, email string) error {
	st := sq.seat(no)
	live, err := s.Checkout.Snaps.Load(ctx, sq.EventID)
	if err != nil && !errors.Is(err, snapshot.ErrNotFound) {
		return err
	}
	if live == nil {
		live = s.snapshotOf(ctx, sq)
	}
	maxAcct := 0
	if live != nil && live.Rules.MaxPerAccount != nil {
		maxAcct = *live.Rules.MaxPerAccount
	}
	capN := 0
	if st.OrderSale != nil && s.Seats != nil {
		if capN, err = s.Seats.CapOf(ctx, sq.OrganiserID, sq.EventID, *st.OrderSale, maxAcct); err != nil {
			return err
		}
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
		// One claim at a time per person (two claims cannot both pass the cap).
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended('squad-claim:' || $1, 0))", claimant); err != nil {
			return err
		}
		cur, err := loadTx(ctx, tx, sq.ID, true)
		if err != nil {
			return err
		}
		cst := cur.seat(no)
		if cst.Status(cur, s.now()) != SeatCovered {
			return problem(http.StatusConflict, apperr.SquadClaimNot, "There is no ticket to claim on this spot.")
		}
		switch {
		case capN > 0 && len(ids) > 0:
			var have int
			if err := tx.QueryRow(ctx, `select coalesce(max(n), 0) from (select sum(tickets) as n from sales.cap_ledger
				where event_id = $1 and identity_hash = any($2) group by identity_hash) x`, cur.EventID, ids).Scan(&have); err != nil {
				return err
			}
			legacy, err := checkout.LegacyTicketsTx(ctx, tx, cur.EventID, claimant, email, "")
			if err != nil {
				return err
			}
			if have+legacy+1 > capN {
				return apperr.New(http.StatusUnprocessableEntity, apperr.CapReached, "You have reached the most tickets one person can buy for this event.", false).With("max", capN).With("left", 0)
			}
		case maxAcct > 0 && live != nil:
			have, err := checkout.TicketsOfTx(ctx, tx, cur.EventID, claimant, live)
			if err != nil {
				return err
			}
			if have+1 > maxAcct {
				return apperr.New(http.StatusUnprocessableEntity, apperr.CapReached, fmt.Sprintf("At most %d tickets per person for this event.", maxAcct), false).With("max", maxAcct).With("left", 0)
			}
		}
		var tid string
		var gen int
		err = tx.QueryRow(ctx, `select id::text, generation from sales.tickets where order_id = $1 and state <> 'cancelled' order by line_no, unit_no limit 1 for update`, cst.OrderID).Scan(&tid, &gen)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.New(http.StatusConflict, apperr.SquadIssuing, "The ticket is still being issued. Try again in a moment.", true)
		}
		if err != nil {
			return err
		}
		var scanned bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from sales.ticket_scans where ticket_id = $1 and result = 'admitted')`, tid).Scan(&scanned); err != nil {
			return err
		}
		if scanned {
			return problem(http.StatusConflict, apperr.SquadClaimNot, "This ticket was already used at the door.").With("status", "scanned")
		}
		if _, err := tickets.ReissueTx(ctx, tx, tid, gen, tickets.Change{Reason: "squad_claimed", HolderKind: "account", HolderID: claimant, ClearName: true}); err != nil {
			return err
		}
		if len(ids) > 0 {
			if _, err := tx.Exec(ctx, `delete from sales.cap_ledger where order_id = $1`, cst.OrderID); err != nil {
				return err
			}
			for _, x := range ids {
				if _, err := tx.Exec(ctx, `insert into sales.cap_ledger (organiser_id, event_id, identity_hash, order_id, tickets) values ($1, $2, $3, $4, 1)
					on conflict (organiser_id, order_id, identity_hash) do nothing`, cur.OrganiserID, cur.EventID, x, cst.OrderID); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `update sales.squad_seats set claimed_by = $3, claimed_ticket_id = $4, claimed_at = now(),
			claim_requested_by = null, claim_requested_name = null, claim_requested_at = null, claim_requested_ids = null where squad_id = $1 and seat_no = $2`,
			sq.ID, no, claimant, tid); err != nil {
			return err
		}
		return touchTx(ctx, tx, sq.ID)
	})
	if err != nil {
		return err
	}
	seatsClaimed.Inc()
	s.log().Info("squad ticket claimed", "squad", sq.ID, "seat", no)
	return nil
}
