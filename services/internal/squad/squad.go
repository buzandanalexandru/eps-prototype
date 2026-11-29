// Package squad is squad buy (step 8; F1, O7): one fan holds tickets for a group, each friend pays
// their own share from a personal link, unpaid seats go back to stock at the deadline unless the
// leader covers them, and each friend holds and names their own ticket.
//
// A squad is N seat orders of one unit each (design D1). Each seat's unit is one inventory hold for
// the squad's whole life (hold id = the seat's first order id, squad_seats.hold_ref); the seat's
// current order carries it, and a friend who joins gets a fresh order that takes it over
// (checkout.HandOverTx), so stock never moves while a squad lives and every payment, refund, ticket
// and status page is the normal checkout's. Every change to a squad's seats runs under the squad's
// row lock; every payment runs under its order's row lock, so a seat is paid at most once and a
// member's money only moves on their own Pay press.
package squad

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/botdefence"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Squad states.
const (
	Forming  = "forming"
	Active   = "active"
	Complete = "complete"
	Closed   = "closed"
	Expired  = "expired"
)

// Seat statuses (derived from the seat's current order, design D4).
const (
	SeatOpen     = "open"     // anyone with the link may join
	SeatJoined   = "joined"   // a friend joined and may pay (their lock is live)
	SeatPaying   = "paying"   // a payment is in progress
	SeatPaid     = "paid"     // paid by the person who joined (the leader's own seat too)
	SeatCovered  = "covered"  // paid by the leader; the friend may claim the ticket
	SeatClaimed  = "claimed"  // a covered seat whose ticket the friend claimed
	SeatReleased = "released" // given back to stock (deadline, the leader, or the squad expired)
	SeatCovering = "covering" // leader views only: the leader's own cover payment in progress
)

// Limits.
const (
	MinSize = 2
	MaxSize = 10
	// JoinLock is how long a friend who joined keeps the seat to pay (capped at the deadline).
	JoinLock = 10 * time.Minute
	// DefaultWindow is the squad window when the snapshot names none.
	DefaultWindow = 30
	// LinkLife is how long a link still shows its squad's outcome after the squad ended.
	LinkLife = 30 * 24 * time.Hour
	// FailedLookupsPerMinute is how many unknown links one client may try per minute (D3).
	FailedLookupsPerMinute = 20
	// HandoversPer10Min is how often one seat may change hands in 10 minutes (review D-d).
	HandoversPer10Min = 8
	// QueuedWindowMax caps the squad window while the sale uses the waiting room (review D-d).
	QueuedWindowMax = 60
)

var (
	squadsCreated = metrics.NewCounter("eps_squads_created_total", "Squads started.")
	seatsJoined   = metrics.NewCounter("eps_squad_seats_joined_total", "Squad seats a friend joined.")
	seatsPaid     = metrics.NewCounter("eps_squad_seats_paid_total", "Squad seats paid.")
	seatsCovered  = metrics.NewCounter("eps_squad_seats_covered_total", "Squad seats the leader took over to cover.")
	seatsClaimed  = metrics.NewCounter("eps_squad_seats_claimed_total", "Covered squad seats a friend claimed.")
	seatsReleased = metrics.NewCounter("eps_squad_seats_released_total", "Squad seats given back to stock.")
	linkMisses    = metrics.NewCounter("eps_squad_link_misses_total", "Squad link lookups with an unknown token.")
	linkLimited   = metrics.NewCounter("eps_squad_link_rate_limited_total", "Squad link lookups refused by the per-client limit.")
)

func ended(state string) *metrics.Counter {
	return metrics.NewCounter("eps_squads_ended_total", "Squads ended, by outcome.", "state", state)
}

// SeatGate is the on-sale engine's part in squad buy (onsale.Gate): a friend's cap for one seat,
// and the cap identities a claim moves.
type SeatGate interface {
	BeforeSeat(ctx context.Context, h checkout.GateHold, saleID string) (*checkout.GateResult, error)
	IdentitiesOf(org string, b checkout.Buyer) []string
	PaidTickets(ctx context.Context, org, event string, b checkout.Buyer, ids []string) (int, error)
	CapOf(ctx context.Context, org, event, saleID string, maxPerAccount int) (int, error)
}

// Service keeps squads.
type Service struct {
	Pool     *pgxpool.Pool
	Checkout *checkout.Service
	Snaps    checkout.SnapshotSource
	// Gate checks the leader's pass and caps (nil: no on-sale engine); Seats a friend's cap.
	Gate  checkout.Gate
	Seats SeatGate
	// Caps keeps the leader's cap entries of unpaid seats (nil: none).
	Caps *botdefence.Caps
	// Ended ends an order's pass and cap entry at once (the worker's consumer is the backstop).
	Ended func(ctx context.Context, o *checkout.Order, how string)
	// Redis limits unknown link lookups per client (nil: no limit).
	Redis *redis.Client
	// LinkKey derives the seat link tokens (from ORDER_LINK_KEY).
	LinkKey []byte
	Log     *slog.Logger
	Now     func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Squad is a squad as stored, with its seats.
type Squad struct {
	ID              string
	OrganiserID     string
	EventID         string
	SnapshotVersion int
	SaleID          *string
	ProductID       string
	Instance        *string
	Size            int
	LeaderKind      string
	LeaderID        string
	LeaderName      *string
	State           string
	WindowMinutes   int
	Deadline        time.Time
	UnitAllInMinor  int64
	Currency        string
	Locale          string
	CreatedAt       time.Time
	ActivatedAt     *time.Time
	EndedAt         *time.Time
	Seats           []*Seat
	// Version changes with any change a page shows (review D-f).
	Version string
}

// Seat is one seat with its current order's state.
type Seat struct {
	No            int
	HoldRef       string
	OrderID       string
	TokenVersion  int
	PayerID       *string
	LockUntil     *time.Time
	DisplayName   *string
	Covered       bool
	PaidAt        *time.Time
	ReleasedAt    *time.Time
	ClaimedBy     *string
	ClaimedTicket *string
	ClaimedAt     *time.Time
	LastJoinedBy  *string
	// Someone asked for the covered ticket (review D-c).
	ClaimRequestedBy   *string
	ClaimRequestedName *string
	ClaimRequestedIDs  *string
	// The current order.
	OrderState string
	OrderBuyer string
	OrderHold  time.Time
	OrderSale  *string
}

// placeholder is the buyer of a seat nobody has joined: no token's subject can ever equal it.
func placeholder(squadID string, no int) string {
	return "squad:" + squadID + ":" + strconv.Itoa(no)
}

func isPlaceholder(buyer string) bool { return strings.HasPrefix(buyer, "squad:") }

// Status is the seat's status now.
func (st *Seat) Status(sq *Squad, now time.Time) string {
	switch st.OrderState {
	case checkout.Paid, checkout.Issued:
		switch {
		case st.ClaimedAt != nil:
			return SeatClaimed
		case st.Covered && st.No > 1:
			return SeatCovered
		}
		return SeatPaid
	case checkout.Paying:
		return SeatPaying
	case checkout.Held, checkout.PaymentFailed:
		if sq.State != Forming && sq.State != Active {
			return SeatReleased
		}
		if !isPlaceholder(st.OrderBuyer) && st.OrderState == checkout.Held && st.LockUntil != nil && st.LockUntil.After(now) {
			return SeatJoined
		}
		return SeatOpen
	}
	return SeatReleased
}

// unpaid reports a seat that holds stock but is not paid.
func (st *Seat) live() bool {
	return st.OrderState == checkout.Held || st.OrderState == checkout.PaymentFailed || st.OrderState == checkout.Paying
}

func (st *Seat) paid() bool {
	return st.OrderState == checkout.Paid || st.OrderState == checkout.Issued
}

const squadCols = `id::text, organiser_id::text, event_id::text, snapshot_version, sale_id::text, product_id::text, instance_id, size, leader_kind, leader_id, leader_name,
	state, window_minutes, deadline, unit_all_in_minor, currency, locale, created_at, activated_at, ended_at`

const seatQuery = `select s.seat_no, s.hold_ref, s.order_id::text, s.token_version, s.payer_id, s.lock_until, s.display_name, s.covered, s.paid_at, s.released_at,
		s.claimed_by, s.claimed_ticket_id::text, s.claimed_at, s.last_joined_by, s.claim_requested_by, s.claim_requested_name, s.claim_requested_ids,
		o.state, o.buyer_id, o.hold_expires_at, o.sale_id::text
		from sales.squad_seats s join sales.orders o on o.organiser_id = s.organiser_id and o.id = s.order_id
		where s.squad_id = $1 order by s.seat_no`

// loadTx reads a squad and its seats (lock: the squad's row FOR UPDATE, which every seat change takes first).
func loadTx(ctx context.Context, tx pgx.Tx, id string, lock bool) (*Squad, error) {
	q := "select " + squadCols + " from sales.squads where id = $1"
	if lock {
		q += " for update"
	}
	var sq Squad
	err := tx.QueryRow(ctx, q, id).Scan(&sq.ID, &sq.OrganiserID, &sq.EventID, &sq.SnapshotVersion, &sq.SaleID, &sq.ProductID, &sq.Instance, &sq.Size, &sq.LeaderKind, &sq.LeaderID, &sq.LeaderName,
		&sq.State, &sq.WindowMinutes, &sq.Deadline, &sq.UnitAllInMinor, &sq.Currency, &sq.Locale, &sq.CreatedAt, &sq.ActivatedAt, &sq.EndedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	sq.Version, err = versionTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, seatQuery, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var st Seat
		if err := rows.Scan(&st.No, &st.HoldRef, &st.OrderID, &st.TokenVersion, &st.PayerID, &st.LockUntil, &st.DisplayName, &st.Covered, &st.PaidAt, &st.ReleasedAt,
			&st.ClaimedBy, &st.ClaimedTicket, &st.ClaimedAt, &st.LastJoinedBy, &st.ClaimRequestedBy, &st.ClaimRequestedName, &st.ClaimRequestedIDs, &st.OrderState, &st.OrderBuyer, &st.OrderHold, &st.OrderSale); err != nil {
			return nil, err
		}
		sq.Seats = append(sq.Seats, &st)
	}
	return &sq, rows.Err()
}

func (sq *Squad) seat(no int) *Seat {
	for _, st := range sq.Seats {
		if st.No == no {
			return st
		}
	}
	return nil
}

func (sq *Squad) paidCount() int {
	n := 0
	for _, st := range sq.Seats {
		if st.paid() {
			n++
		}
	}
	return n
}

// organiserOf finds a squad's organiser by its id ("" when none).
func (s *Service) organiserOf(ctx context.Context, id string) (string, error) {
	var org *string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select sales.squad_organiser($1::uuid)::text", id).Scan(&org)
	})
	if err != nil || org == nil {
		return "", err
	}
	return *org, nil
}

// emitTx writes a squad event to the outbox (topic orders: squads are order activity).
func emitTx(ctx context.Context, tx pgx.Tx, sq *Squad, typ string, extra map[string]any) error {
	payload := map[string]any{"squadId": sq.ID, "eventId": sq.EventID, "productId": sq.ProductID, "size": sq.Size, "paid": sq.paidCount(), "state": sq.State}
	for k, v := range extra {
		payload[k] = v
	}
	_, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: typ, OrganiserID: sq.OrganiserID, EventID: sq.EventID, Payload: payload})
	return err
}

// ---------------------------------------------------------------------------------------------
// Seat links (design D3): 128 bits from an HMAC of squad, seat and version with a key derived from
// ORDER_LINK_KEY, stored only as their SHA-256. The leader can always show a seat's current link
// (it is recomputed, never stored), and replacing it bumps the version.

func (s *Service) tokenFor(squadID string, no, version int) string {
	m := hmac.New(sha256.New, append([]byte("eps-squad-seat-links:"), s.LinkKey...))
	m.Write([]byte(squadID + "|" + strconv.Itoa(no) + "|" + strconv.Itoa(version)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// validToken is the token's shape (22 base64url characters).
func validToken(t string) bool {
	if len(t) != 22 {
		return false
	}
	for _, c := range t {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// cleanName is a display name a person chose: trimmed, 1 to 40 characters, no control characters.
func cleanName(v string) (string, bool) {
	v = strings.TrimSpace(v)
	n := 0
	for _, r := range v {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return "", false
		}
		n++
	}
	return v, n >= 1 && n <= 40
}

func notFound() *apperr.Problem {
	return apperr.New(http.StatusNotFound, apperr.SquadNotFound, "This squad link is not valid.", false)
}

func problem(status int, code, detail string) *apperr.Problem {
	return apperr.New(status, code, detail, false)
}

// rateLimited counts an unknown link for a client and reports whether it is over the limit.
func (s *Service) missed(ctx context.Context, client string) bool {
	linkMisses.Inc()
	if s.Redis == nil || client == "" {
		return false
	}
	k, err := redisx.PlatformKey("rl", "squad-link", client, strconv.FormatInt(s.now().Unix()/60, 10))
	if err != nil {
		return false
	}
	n, err := s.Redis.Incr(ctx, k).Result()
	if err != nil {
		return false
	}
	_ = s.Redis.Expire(ctx, k, 70*time.Second).Err()
	return n > FailedLookupsPerMinute
}

// limited reports whether a client is already over the unknown-link limit (checked before a lookup).
func (s *Service) limited(ctx context.Context, client string) bool {
	if s.Redis == nil || client == "" {
		return false
	}
	k, err := redisx.PlatformKey("rl", "squad-link", client, strconv.FormatInt(s.now().Unix()/60, 10))
	if err != nil {
		return false
	}
	n, err := s.Redis.Get(ctx, k).Int64()
	return err == nil && n >= FailedLookupsPerMinute
}

func rateProblem() *apperr.Problem {
	linkLimited.Inc()
	return apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many unknown links from this connection. Wait a minute.", true)
}

// seatOf finds the seat a token opens (organiser, squad, seat) or nothing.
func (s *Service) seatOf(ctx context.Context, token string) (org, squadID string, no int, err error) {
	if !validToken(token) {
		return "", "", 0, nil
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select organiser_id::text, squad_id::text, seat_no from sales.squad_seat_by_token($1)", hashToken(token)).Scan(&org, &squadID, &no)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, nil
	}
	return org, squadID, no, err
}

// snapshotOf is the squad's snapshot version (names, dates), best effort.
func (s *Service) snapshotOf(ctx context.Context, sq *Squad) *snapshot.Snapshot {
	if s.Snaps == nil {
		return nil
	}
	snap, err := s.Snaps.LoadVersion(ctx, sq.EventID, sq.SnapshotVersion)
	if err != nil {
		return nil
	}
	return snap
}

func (s *Service) end(ctx context.Context, o *checkout.Order, how string) {
	if s.Ended != nil && o != nil {
		s.Ended(context.WithoutCancel(ctx), o, how)
	}
}
