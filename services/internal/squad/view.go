package squad

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Roles of a view.
const (
	RoleLeader = "leader"
	RoleMember = "member"
	RoleLink   = "link" // someone who opened a seat link
)

// SeatView is one seat as a view shows it (design D8): its state, and for the leader the name the
// friend chose and the seat's current link; never an email, a payment method or a ticket's name.
type SeatView struct {
	No          int    `json:"no"`
	Status      string `json:"status"`
	DisplayName string `json:"displayName,omitempty"`
	Link        string `json:"link,omitempty"`
	You         bool   `json:"you,omitempty"`
}

// View is a squad for one caller.
type View struct {
	ID             string        `json:"id"`
	EventID        string        `json:"eventId"`
	State          string        `json:"state"`
	Role           string        `json:"role"`
	Size           int           `json:"size"`
	Paid           int           `json:"paid"`
	Deadline       time.Time     `json:"deadline"`
	ServerTime     time.Time     `json:"serverTime"`
	WindowMinutes  int           `json:"windowMinutes"`
	LeaderName     string        `json:"leaderName"`
	EventName      snapshot.L10n `json:"eventName"`
	ProductName    snapshot.L10n `json:"productName"`
	Instance       *string       `json:"instance,omitempty"`
	UnitAllInMinor int64         `json:"unitAllInMinor"`
	Currency       string        `json:"currency"`
	Seats          []SeatView    `json:"seats"`
	// The leader's own order (seat 1): the leader pays it first.
	LeaderOrderID string `json:"leaderOrderId,omitempty"`
	// Link views: the seat this link opens and what the caller may do with it.
	Seat *LinkSeat `json:"seat,omitempty"`
	// Instalments are offered on this product (the friend may pay the first instalment).
	Instalments bool `json:"instalments"`

	org string
}

// OrganiserOf is the squad's organiser (not shown).
func (v *View) OrganiserOf() string { return v.org }

// LinkSeat is the seat a link opens, as the caller sees it.
type LinkSeat struct {
	No     int    `json:"no"`
	Status string `json:"status"`
	// Mine: the caller joined (or paid, or claimed) this seat; OrderID is their order.
	Mine    bool   `json:"mine"`
	OrderID string `json:"orderId,omitempty"`
	// CanJoin, CanClaim: what the caller may do now.
	CanJoin  bool `json:"canJoin"`
	CanClaim bool `json:"canClaim"`
	// Refunded: the caller paid after the spot was released; the payment was refunded.
	Refunded bool `json:"refunded"`
	// Leader: the caller leads this squad (the link is for a friend).
	Leader bool `json:"leader"`
}

func (s *Service) view(ctx context.Context, sq *Squad, role, caller string) *View {
	now := s.now()
	v := &View{org: sq.OrganiserID, ID: sq.ID, EventID: sq.EventID, State: sq.State, Role: role, Size: sq.Size, Paid: sq.paidCount(), Deadline: sq.Deadline, ServerTime: now.UTC(),
		WindowMinutes: sq.WindowMinutes, UnitAllInMinor: sq.UnitAllInMinor, Currency: sq.Currency, Instance: sq.Instance, Seats: []SeatView{}}
	if sq.LeaderName != nil {
		v.LeaderName = *sq.LeaderName
	}
	if snap := s.snapshotOf(ctx, sq); snap != nil {
		v.EventName = snap.Event.Name
		if p := snap.Product(sq.ProductID); p != nil {
			v.ProductName = p.Name
			v.Instalments = p.Instalments != nil
		}
	}
	for _, st := range sq.Seats {
		sv := SeatView{No: st.No, Status: st.Status(sq, now), You: caller != "" && (st.OrderBuyer == caller || (st.ClaimedBy != nil && *st.ClaimedBy == caller))}
		if role == RoleLeader {
			if st.DisplayName != nil && st.No > 1 {
				sv.DisplayName = *st.DisplayName
			}
			if st.No > 1 && (sv.Status == SeatOpen || sv.Status == SeatJoined || sv.Status == SeatCovered) && (sq.State == Forming || sq.State == Active || sv.Status == SeatCovered) {
				sv.Link = s.tokenFor(sq.ID, st.No, st.TokenVersion)
			}
		}
		v.Seats = append(v.Seats, sv)
	}
	if role == RoleLeader {
		v.LeaderOrderID = sq.seat(1).OrderID
	}
	return v
}

// View is a squad for its leader or a member (someone who joined, paid or claimed a seat);
// anyone else gets "not found".
func (s *Service) View(ctx context.Context, b checkout.Buyer, id string) (*View, error) {
	org, err := s.organiserOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if org == "" || b.ID == "" {
		return nil, notFound()
	}
	var sq *Squad
	if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		sq, err = loadTx(ctx, tx, id, false)
		return err
	}); err != nil {
		return nil, err
	}
	if sq.LeaderID == b.ID {
		return s.view(ctx, sq, RoleLeader, b.ID), nil
	}
	for _, st := range sq.Seats {
		if st.OrderBuyer == b.ID || (st.PayerID != nil && *st.PayerID == b.ID && st.paid()) || (st.ClaimedBy != nil && *st.ClaimedBy == b.ID) {
			return s.view(ctx, sq, RoleMember, b.ID), nil
		}
	}
	return nil, notFound()
}

// LinkView is what a seat link shows (design D3): the event, the leader's name, the share price,
// the deadline, how many seats are paid, and this seat's state for the caller. Unknown tokens are
// "not found" and counted per client (rate limited).
func (s *Service) LinkView(ctx context.Context, b checkout.Buyer, token, client string) (*View, error) {
	sq, no, err := s.byToken(ctx, token, client)
	if err != nil {
		return nil, err
	}
	return s.linkView(ctx, sq, no, b), nil
}

func (s *Service) byToken(ctx context.Context, token, client string) (*Squad, int, error) {
	if s.limited(ctx, client) {
		return nil, 0, rateProblem()
	}
	org, id, no, err := s.seatOf(ctx, token)
	if err != nil {
		return nil, 0, err
	}
	if org == "" {
		if s.missed(ctx, client) {
			return nil, 0, rateProblem()
		}
		return nil, 0, notFound()
	}
	var sq *Squad
	if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		sq, err = loadTx(ctx, tx, id, false)
		return err
	}); err != nil {
		return nil, 0, err
	}
	if sq.EndedAt != nil && s.now().Sub(*sq.EndedAt) > LinkLife {
		return nil, 0, notFound()
	}
	return sq, no, nil
}

func (s *Service) linkView(ctx context.Context, sq *Squad, no int, b checkout.Buyer) *View {
	v := s.view(ctx, sq, RoleLink, b.ID)
	st := sq.seat(no)
	now := s.now()
	ls := &LinkSeat{No: no, Status: st.Status(sq, now), Leader: b.ID != "" && b.ID == sq.LeaderID}
	mine := b.ID != "" && (st.OrderBuyer == b.ID || (st.ClaimedBy != nil && *st.ClaimedBy == b.ID))
	if mine {
		ls.Mine = true
		ls.OrderID = st.OrderID
	}
	ls.CanJoin = sq.State == Active && now.Before(sq.Deadline) && !ls.Leader && (ls.Status == SeatOpen || (ls.Status == SeatJoined && mine))
	ls.CanClaim = ls.Status == SeatCovered && !ls.Leader
	if b.ID != "" && !ls.Leader && ls.Status != SeatPaid && ls.Status != SeatClaimed {
		// A friend whose payment came after the spot was given away (released, or the friend's
		// order handed on), and was refunded.
		ls.Refunded = s.refundedFor(ctx, sq, b.ID)
	}
	v.Seat = ls
	return v
}

// refundedFor reports a caller's refunded seat order in this squad (a late payment, design D5).
func (s *Service) refundedFor(ctx context.Context, sq *Squad, buyer string) bool {
	var n int
	_ = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select count(*) from sales.orders where squad_id = $1 and buyer_id = $2 and state = 'refunded'", sq.ID, buyer).Scan(&n)
	})
	return n > 0
}
