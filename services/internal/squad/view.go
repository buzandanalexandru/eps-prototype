package squad

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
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
	// ReleasedBy says why a released seat was released: leader, deadline or squad (the leader
	// never paid).
	ReleasedBy string `json:"releasedBy,omitempty"`
	// ClaimRequest (leader views): the name of someone asking for this covered ticket (review D-c).
	ClaimRequest string `json:"claimRequest,omitempty"`
	// OrderID (leader views, the leader's own live cover order): to continue paying it.
	OrderID string `json:"orderId,omitempty"`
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
	// Version changes whenever anything a page shows changed (review D-f); a poll that sends it
	// back gets "not modified".
	Version string `json:"version"`
	// Account (link views): the caller is signed in, so a claim needs no sign-in.
	Account bool `json:"account,omitempty"`

	org string
}

// OrganiserOf is the squad's organiser (not shown).
func (v *View) OrganiserOf() string { return v.org }

// LinkSeat is the seat a link opens, as the caller sees it.
type LinkSeat struct {
	No     int    `json:"no"`
	Status string `json:"status"`
	// Mine: the caller joined (or paid, or claimed) this seat; OrderID is their own order (never the
	// leader's order a claimant's ticket came from: review sec L5).
	Mine    bool   `json:"mine"`
	OrderID string `json:"orderId,omitempty"`
	// CanJoin, CanClaim: what the caller may do now; ClaimPending: the caller asked the leader.
	CanJoin      bool `json:"canJoin"`
	CanClaim     bool `json:"canClaim"`
	ClaimPending bool `json:"claimPending"`
	// LockUntil: until when the caller's joined seat is theirs to pay (review D-e).
	LockUntil *time.Time `json:"lockUntil,omitempty"`
	// Refunded: the caller paid after the spot was released; the payment was refunded.
	Refunded bool `json:"refunded"`
	// Leader: the caller leads this squad (the link is for a friend).
	Leader     bool   `json:"leader"`
	ReleasedBy string `json:"releasedBy,omitempty"`
}

func releasedBy(sq *Squad, st *Seat) string {
	switch {
	case sq.State == Expired:
		return "squad"
	case st.OrderState == checkout.Cancelled:
		return "leader"
	}
	return "deadline"
}

func (s *Service) view(ctx context.Context, sq *Squad, role, caller string) *View {
	now := s.now()
	v := &View{org: sq.OrganiserID, ID: sq.ID, EventID: sq.EventID, State: sq.State, Role: role, Size: sq.Size, Paid: sq.paidCount(), Deadline: sq.Deadline, ServerTime: now.UTC(),
		WindowMinutes: sq.WindowMinutes, UnitAllInMinor: sq.UnitAllInMinor, Currency: sq.Currency, Instance: sq.Instance, Seats: []SeatView{}, Version: sq.Version}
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
		if sv.Status == SeatReleased {
			sv.ReleasedBy = releasedBy(sq, st)
		}
		if role == RoleLeader {
			if st.DisplayName != nil && st.No > 1 {
				sv.DisplayName = *st.DisplayName
			}
			// The leader's own cover order in progress (review D-e): "Your payment in progress".
			if st.No > 1 && st.Covered && st.live() && st.OrderBuyer == sq.LeaderID {
				sv.Status = SeatCovering
				sv.OrderID = st.OrderID
			}
			if st.No > 1 && (sv.Status == SeatOpen || sv.Status == SeatJoined || sv.Status == SeatCovered) && (sq.State == Forming || sq.State == Active || sv.Status == SeatCovered) {
				sv.Link = s.tokenFor(sq.ID, st.No, st.TokenVersion)
			}
			if sv.Status == SeatCovered && st.ClaimRequestedName != nil {
				sv.ClaimRequest = *st.ClaimRequestedName
			}
		}
		v.Seats = append(v.Seats, sv)
	}
	if role == RoleLeader {
		v.LeaderOrderID = sq.seat(1).OrderID
	}
	return v
}

// ErrNotModified is a poll whose version is still current (review D-f).
var ErrNotModified = errors.New("squad: not modified")

// read runs a squad read in one transaction (review D-f): find the organiser (a SECURITY DEFINER
// lookup), scope the transaction to it, answer ErrNotModified when the page's version is current,
// else load the squad and run fn.
func (s *Service) read(ctx context.Context, lookup func(tx pgx.Tx) (org, id string, err error), since string, fn func(tx pgx.Tx, sq *Squad) error) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		org, id, err := lookup(tx)
		if err != nil {
			return err
		}
		if org == "" {
			return notFound()
		}
		if _, err := tx.Exec(ctx, "select set_config('app.organiser_id', $1, true)", org); err != nil {
			return err
		}
		if since != "" {
			v, err := versionTx(ctx, tx, id)
			if err != nil {
				return err
			}
			if v == since {
				return ErrNotModified
			}
		}
		sq, err := loadTx(ctx, tx, id, false)
		if err != nil {
			return err
		}
		return fn(tx, sq)
	})
}

// versionTx is a squad's version: the latest change of the squad or of any of its seat orders.
func versionTx(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	var t time.Time
	err := tx.QueryRow(ctx, `select greatest(q.updated_at, coalesce(max(o.updated_at), q.updated_at)) from sales.squads q
		left join sales.squad_seats s on s.organiser_id = q.organiser_id and s.squad_id = q.id
		left join sales.orders o on o.organiser_id = s.organiser_id and o.id = s.order_id
		where q.id = $1 group by q.updated_at`, id).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", notFound()
	}
	return strconv.FormatInt(t.UnixMicro(), 36), err
}

// View is a squad for its leader or a member (someone who joined, paid or claimed a seat);
// anyone else gets "not found". since: the version the page holds (ErrNotModified when current).
func (s *Service) View(ctx context.Context, b checkout.Buyer, id string) (*View, error) {
	return s.ViewSince(ctx, b, id, "")
}

// ViewSince is View with the page's version.
func (s *Service) ViewSince(ctx context.Context, b checkout.Buyer, id, since string) (*View, error) {
	if b.ID == "" {
		return nil, notFound()
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, notFound()
	}
	var out *View
	err := s.read(ctx, func(tx pgx.Tx) (string, string, error) {
		var org *string
		err := tx.QueryRow(ctx, "select organiser_id::text from sales.squad_version($1::uuid)", id).Scan(&org)
		if errors.Is(err, pgx.ErrNoRows) || org == nil {
			return "", "", nil
		}
		return *org, id, err
	}, since, func(tx pgx.Tx, sq *Squad) error {
		if sq.LeaderID == b.ID {
			out = s.view(ctx, sq, RoleLeader, b.ID)
			return nil
		}
		for _, st := range sq.Seats {
			if st.OrderBuyer == b.ID || (st.PayerID != nil && *st.PayerID == b.ID && st.paid()) || (st.ClaimedBy != nil && *st.ClaimedBy == b.ID) {
				out = s.view(ctx, sq, RoleMember, b.ID)
				return nil
			}
		}
		return notFound()
	})
	return out, err
}

// LinkView is what a seat link shows (design D3): the event, the leader's name, the share price,
// the deadline, how many seats are paid, and this seat's state for the caller. Unknown tokens are
// "not found" and counted per client (rate limited).
func (s *Service) LinkView(ctx context.Context, b checkout.Buyer, token, client string) (*View, error) {
	return s.LinkViewSince(ctx, b, token, client, "")
}

// LinkViewSince is LinkView with the page's version.
func (s *Service) LinkViewSince(ctx context.Context, b checkout.Buyer, token, client, since string) (*View, error) {
	var out *View
	err := s.withToken(ctx, token, client, since, func(tx pgx.Tx, sq *Squad, no int) error {
		out = s.linkViewTx(ctx, tx, sq, no, b)
		return nil
	})
	return out, err
}

// withToken reads the squad a link opens (rate limited on unknown tokens), in one transaction.
func (s *Service) withToken(ctx context.Context, token, client, since string, fn func(tx pgx.Tx, sq *Squad, no int) error) error {
	if s.limited(ctx, client) {
		return rateProblem()
	}
	if !validToken(token) {
		if s.missed(ctx, client) {
			return rateProblem()
		}
		return notFound()
	}
	var no int
	err := s.read(ctx, func(tx pgx.Tx) (string, string, error) {
		var org, id string
		err := tx.QueryRow(ctx, "select organiser_id::text, squad_id::text, seat_no from sales.squad_seat_by_token($1)", hashToken(token)).Scan(&org, &id, &no)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", nil
		}
		return org, id, err
	}, since, func(tx pgx.Tx, sq *Squad) error {
		if sq.EndedAt != nil && s.now().Sub(*sq.EndedAt) > LinkLife {
			return notFound()
		}
		return fn(tx, sq, no)
	})
	var p *apperr.Problem
	if errors.As(err, &p) && p.Code == apperr.SquadNotFound && s.missed(ctx, client) {
		return rateProblem()
	}
	return err
}

func (s *Service) byToken(ctx context.Context, token, client string) (*Squad, int, error) {
	var sq *Squad
	var no int
	err := s.withToken(ctx, token, client, "", func(tx pgx.Tx, x *Squad, n int) error {
		sq, no = x, n
		return nil
	})
	return sq, no, err
}

func (s *Service) linkView(ctx context.Context, sq *Squad, no int, b checkout.Buyer) *View {
	var v *View
	_ = db.WithTx(ctx, s.Pool, db.RoleCore, sq.OrganiserID, func(tx pgx.Tx) error {
		v = s.linkViewTx(ctx, tx, sq, no, b)
		return nil
	})
	return v
}

func (s *Service) linkViewTx(ctx context.Context, tx pgx.Tx, sq *Squad, no int, b checkout.Buyer) *View {
	v := s.view(ctx, sq, RoleLink, b.ID)
	st := sq.seat(no)
	now := s.now()
	ls := &LinkSeat{No: no, Status: st.Status(sq, now), Leader: b.ID != "" && b.ID == sq.LeaderID}
	if ls.Status == SeatReleased {
		ls.ReleasedBy = releasedBy(sq, st)
	}
	bought := b.ID != "" && st.OrderBuyer == b.ID
	claimed := b.ID != "" && st.ClaimedBy != nil && *st.ClaimedBy == b.ID
	if bought || claimed {
		ls.Mine = true
	}
	if bought {
		ls.OrderID = st.OrderID
		if st.LockUntil != nil && st.OrderState == checkout.Held {
			t := *st.LockUntil
			ls.LockUntil = &t
		}
	}
	ls.CanJoin = sq.State == Active && now.Before(sq.Deadline) && !ls.Leader && (ls.Status == SeatOpen || (ls.Status == SeatJoined && bought))
	ls.CanClaim = ls.Status == SeatCovered && !ls.Leader
	ls.ClaimPending = ls.CanClaim && b.ID != "" && st.ClaimRequestedBy != nil && *st.ClaimRequestedBy == b.ID
	// Only when the caller's seat is released or no longer theirs (review D-f): a friend whose
	// payment came after the spot was given away, and was refunded.
	if b.ID != "" && !ls.Leader && (ls.Status == SeatReleased || !ls.Mine) {
		var n int
		if err := tx.QueryRow(ctx, "select count(*) from sales.orders where squad_id = $1 and buyer_id = $2 and state = 'refunded'", sq.ID, b.ID).Scan(&n); err == nil {
			ls.Refunded = n > 0
		}
	}
	v.Seat = ls
	v.Account = b.Kind == "account"
	return v
}
