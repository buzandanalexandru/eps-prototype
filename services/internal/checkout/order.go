package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Order states (design D-1).
const (
	Held          = "held"
	Paying        = "paying"
	PaymentFailed = "payment_failed"
	Paid          = "paid"
	Issued        = "issued"
	Expired       = "expired"
	Cancelled     = "cancelled"
	Refunded      = "refunded"
)

// Order kinds (step 9): new tickets, a resale ticket from its holder, or an upgrade of a ticket.
const (
	KindSale    = "sale"
	KindResale  = "resale"
	KindUpgrade = "upgrade"
)

// LiveStates hold stock without being sold.
var LiveStates = []string{Held, Paying, PaymentFailed}

// allowedFrom is the transition table: target state → states it may be entered from.
var allowedFrom = map[string][]string{
	Paying:        {Held, PaymentFailed},
	Paid:          {Paying, Held, PaymentFailed, Expired, Cancelled}, // the last two only for a late payment that re-took its stock
	PaymentFailed: {Paying},
	Expired:       {Held, PaymentFailed},
	Cancelled:     {Held, PaymentFailed, Paid, Issued}, // paid and issued: only a defaulted instalment plan
	Issued:        {Paid},
	Refunded:      {Paying, PaymentFailed, Expired, Cancelled, Paid}, // paid: only when its stock could not be committed (wallet)
}

// CanMove reports whether the transition table allows from → to.
func CanMove(from, to string) bool {
	for _, f := range allowedFrom[to] {
		if f == from {
			return true
		}
	}
	return false
}

// Buyer is who places an order: an account (user id, and the email when it is verified) or a guest.
type Buyer struct {
	ID    string // user id, or guest:<id>
	Kind  string // account | guest
	Email string // verified email of an account ("" for guests)
	// Step 5: the waiting room's pass and the browser's session secret (headers X-EPS-Pass and
	// X-EPS-Session), required on sales with a waiting room.
	Pass    string
	Session string
	// Sim is set for a simulated fan (step 6): its token names one rehearsal event and its run.
	Sim *SimBuyer
}

// SimBuyer is what a simulator token allows.
type SimBuyer struct {
	Rehearsal string // the rehearsal event id
	Run       string
}

// Line is one priced order line.
type Line struct {
	LineNo                int           `json:"lineNo"`
	ProductID             string        `json:"productId"`
	Name                  snapshot.L10n `json:"name"`
	Qty                   int           `json:"qty"`
	Instance              *string       `json:"instance,omitempty"`
	PriceStepIndex        int           `json:"priceStepIndex"`
	UnitAllInMinor        int64         `json:"unitAllInMinor"`
	UnitFaceMinor         int64         `json:"unitFaceMinor"`
	UnitFanFeeMinor       int64         `json:"unitFanFeeMinor"`
	UnitOrganiserNetMinor int64         `json:"-"`
	// Step 10: the code's discount on each unit (inside UnitAllInMinor already), and whether the
	// product is a ticket (not an add-on; nil on lines held before step 10).
	UnitDiscountMinor int64 `json:"unitDiscountMinor"`
	IsTicket          *bool `json:"-"`
}

// HistoryEntry is one state change.
type HistoryEntry struct {
	From   *string   `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// Order is an order as stored.
type Order struct {
	ID                string           `json:"id"`
	OrganiserID       string           `json:"organiserId"`
	EventID           string           `json:"eventId"`
	SnapshotVersion   int              `json:"snapshotVersion"`
	BuyerKind         string           `json:"buyerKind"`
	BuyerID           string           `json:"-"`
	BuyerEmail        *string          `json:"buyerEmail,omitempty"`
	BuyerName         *string          `json:"buyerName,omitempty"`
	Locale            string           `json:"locale"`
	Currency          string           `json:"currency"`
	State             string           `json:"state"`
	TotalMinor        int64            `json:"totalMinor"`
	FaceMinor         int64            `json:"faceMinor"`
	FanFeeMinor       int64            `json:"fanFeeMinor"`
	OrganiserNetMinor int64            `json:"-"` // the organiser's side, never shown to fans
	Draws             map[string]int64 `json:"-"`
	HoldExpiresAt     time.Time        `json:"holdExpiresAt"`
	HoldBaseExpiresAt time.Time        `json:"-"`
	HoldRef           string           `json:"-"`
	PayPlan           string           `json:"payPlan"`
	Answers           map[string]any   `json:"answers"`
	DetailsGiven      bool             `json:"detailsGiven"`
	LastErrorCode     *string          `json:"lastErrorCode,omitempty"`
	CreatedAt         time.Time        `json:"createdAt"`
	PaidAt            *time.Time       `json:"paidAt,omitempty"`
	// Step 5: the sale moment, the queue place whose pass held it, the cap identity (a hash) and
	// the sale's cap per person, and whether a one-time code is asked before payment.
	SaleID       *string    `json:"saleId,omitempty"`
	PassQID      *string    `json:"-"`
	CapIdentity  *string    `json:"-"`
	CapPerPerson *int       `json:"-"`
	CapTickets   *int       `json:"-"`
	OTPRequired  bool       `json:"otpRequired"`
	OTPVerified  *time.Time `json:"otpVerifiedAt,omitempty"`
	// Step 6: a rehearsal order (kept out of reports) and the simulator run that made it.
	Rehearsal bool    `json:"rehearsal"`
	SimRunID  *string `json:"-"`
	// Step 8: the squad this seat order belongs to (squad buy: a late success on a released seat
	// is refunded, never re-taken).
	SquadID *string `json:"squadId,omitempty"`
	// Step 9: what the order buys (sale, resale or upgrade), the ticket a resale or upgrade order
	// is for and the listing a resale order buys.
	Kind      string  `json:"kind"`
	TicketID  *string `json:"ticketId,omitempty"`
	ListingID *string `json:"listingId,omitempty"`
	// Step 10: the shop it was sold in (nil: the main shop), its attribution (decided once, at
	// hold time; the organiser's side only) and the discount inside its total.
	Channel       *string        `json:"channel,omitempty"`
	PromoterID    *string        `json:"-"`
	AttrSource    *string        `json:"-"`
	CodeID        *string        `json:"-"`
	LinkID        *string        `json:"-"`
	DiscountMinor int64          `json:"discountMinor"`
	Lines         []Line         `json:"lines"`
	History       []HistoryEntry `json:"history"`
}

// SnapshotSource is the published sale terms (snapshot.Store).
type SnapshotSource interface {
	Load(ctx context.Context, eventID string) (*snapshot.Snapshot, error)
	LoadVersion(ctx context.Context, eventID string, version int) (*snapshot.Snapshot, error)
}

// Service is the checkout: holds, orders and their states.
type Service struct {
	Pool  *pgxpool.Pool
	Inv   Inventory
	Snaps SnapshotSource
	Links *Links
	Log   *slog.Logger
	Now   func() time.Time
	// Gate is the on-sale engine (step 5); nil means no pass or sale caps.
	Gate Gate
	// Ended ends an order's pass and cap entry at once when it is paid ("used") or cancelled
	// ("revoked"), so a shopping place frees without waiting for the event consumer (step 5
	// review spec M6; the worker's consumer stays as the backstop).
	Ended func(ctx context.Context, o *Order, how string)
	// SquadPaid settles a squad at once after one of its seat orders was paid (step 8; the worker's
	// squad sweep is the backstop).
	SquadPaid func(ctx context.Context, o *Order)
	// Specials complete resale and upgrade orders (step 9) inside the paid transaction, by kind.
	Specials map[string]Special
	// Access checks a lottery's access code before a hold of a product a lottery holds (step 9).
	Access AccessGate
	// Promo resolves codes, links and access-only shops at hold time (step 10).
	Promo Promo

	rebuilds singleflight.Group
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

// ErrNotFound means no such order (or not visible to the caller).
var ErrNotFound = errors.New("checkout: order not found")

func notFound() *apperr.Problem {
	return apperr.New(http.StatusNotFound, apperr.OrderNotFound, "Order not found.", false)
}

// OrganiserOf finds the organiser of an order by its id ("" when there is none).
func (s *Service) OrganiserOf(ctx context.Context, orderID string) (string, error) {
	var org *string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select sales.order_organiser($1::uuid)::text", orderID).Scan(&org)
	})
	if err != nil || org == nil {
		return "", err
	}
	return *org, nil
}

const orderCols = `id::text, organiser_id::text, event_id::text, snapshot_version, buyer_kind, buyer_id, buyer_email, buyer_name, locale, currency, state,
	total_minor, face_minor, fan_fee_minor, organiser_net_minor, draws, hold_expires_at, hold_base_expires_at, hold_ref, pay_plan, answers, details_given, last_error_code, created_at, paid_at,
	sale_id::text, pass_qid, cap_identity, cap_per_person, cap_tickets, otp_required, otp_verified_at, rehearsal, sim_run_id::text, squad_id::text,
	kind, ticket_id::text, listing_id::text, channel, promoter_id::text, attr_source, code_id::text, link_id::text, discount_minor`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	var draws, answers []byte
	err := row.Scan(&o.ID, &o.OrganiserID, &o.EventID, &o.SnapshotVersion, &o.BuyerKind, &o.BuyerID, &o.BuyerEmail, &o.BuyerName, &o.Locale, &o.Currency, &o.State,
		&o.TotalMinor, &o.FaceMinor, &o.FanFeeMinor, &o.OrganiserNetMinor, &draws, &o.HoldExpiresAt, &o.HoldBaseExpiresAt, &o.HoldRef, &o.PayPlan, &answers, &o.DetailsGiven, &o.LastErrorCode, &o.CreatedAt, &o.PaidAt,
		&o.SaleID, &o.PassQID, &o.CapIdentity, &o.CapPerPerson, &o.CapTickets, &o.OTPRequired, &o.OTPVerified, &o.Rehearsal, &o.SimRunID, &o.SquadID,
		&o.Kind, &o.TicketID, &o.ListingID, &o.Channel, &o.PromoterID, &o.AttrSource, &o.CodeID, &o.LinkID, &o.DiscountMinor)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(draws, &o.Draws)
	_ = json.Unmarshal(answers, &o.Answers)
	if o.Answers == nil {
		o.Answers = map[string]any{}
	}
	return &o, nil
}

// LoadTx reads an order with its lines and history inside a transaction (lock: FOR UPDATE).
func LoadTx(ctx context.Context, tx pgx.Tx, orderID string, lock bool) (*Order, error) {
	q := "select " + orderCols + " from sales.orders where id = $1"
	if lock {
		q += " for update"
	}
	o, err := scanOrder(tx.QueryRow(ctx, q, orderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `select line_no, product_id::text, qty, instance_id, price_step_index, unit_all_in_minor, unit_face_minor, unit_fan_fee_minor, unit_organiser_net_minor, unit_discount_minor, unit_is_ticket
		from sales.order_lines where order_id = $1 order by line_no`, orderID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l Line
		if err := rows.Scan(&l.LineNo, &l.ProductID, &l.Qty, &l.Instance, &l.PriceStepIndex, &l.UnitAllInMinor, &l.UnitFaceMinor, &l.UnitFanFeeMinor, &l.UnitOrganiserNetMinor, &l.UnitDiscountMinor, &l.IsTicket); err != nil {
			rows.Close()
			return nil, err
		}
		o.Lines = append(o.Lines, l)
	}
	rows.Close()
	hrows, err := tx.Query(ctx, `select from_state, to_state, reason, at from sales.order_history where order_id = $1 order by seq`, orderID)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var h HistoryEntry
		if err := hrows.Scan(&h.From, &h.To, &h.Reason, &h.At); err != nil {
			hrows.Close()
			return nil, err
		}
		o.History = append(o.History, h)
	}
	hrows.Close()
	return o, hrows.Err()
}

// Get reads an order by id (under its organiser's scope), with product names from its snapshot.
func (s *Service) Get(ctx context.Context, orderID string) (*Order, error) {
	org, err := s.OrganiserOf(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if org == "" {
		return nil, ErrNotFound
	}
	return s.GetIn(ctx, org, orderID)
}

// GetIn reads an order of a known organiser.
func (s *Service) GetIn(ctx context.Context, org, orderID string) (*Order, error) {
	var o *Order
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		o, err = LoadTx(ctx, tx, orderID, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.name(ctx, o)
	return o, nil
}

// name fills product names from the order's snapshot version (best effort).
func (s *Service) name(ctx context.Context, o *Order) {
	if s.Snaps == nil {
		return
	}
	snap, err := s.Snaps.LoadVersion(ctx, o.EventID, o.SnapshotVersion)
	if err != nil {
		return
	}
	for i := range o.Lines {
		if p := snap.Product(o.Lines[i].ProductID); p != nil {
			o.Lines[i].Name = p.Name
		}
	}
}

// Transition moves an order inside tx, guarded by the transition table: the UPDATE succeeds only
// from an allowed state, so of two racing transitions exactly one wins. It returns the state the
// order was in and whether it moved. set adds column assignments (SQL with $4.. args).
func Transition(ctx context.Context, tx pgx.Tx, orderID, to, reason string, set string, args ...any) (string, bool, error) {
	from := allowedFrom[to]
	if len(from) == 0 {
		return "", false, errors.New("checkout: unknown target state " + to)
	}
	q := `with old as (select state from sales.orders where id = $1 for update)
		update sales.orders o set state = $2, updated_at = now()` + set + `
		from old where o.id = $1 and old.state = any($3) returning old.state`
	var prev string
	err := tx.QueryRow(ctx, q, append([]any{orderID, to, from}, args...)...).Scan(&prev)
	if errors.Is(err, pgx.ErrNoRows) {
		var cur string
		if err := tx.QueryRow(ctx, "select state from sales.orders where id = $1", orderID).Scan(&cur); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return "", false, ErrNotFound
			}
			return "", false, err
		}
		return cur, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(ctx, `insert into sales.order_history (organiser_id, order_id, from_state, to_state, reason)
		select organiser_id, id, $2, $3, $4 from sales.orders where id = $1`, orderID, prev, to, reason); err != nil {
		return "", false, err
	}
	return prev, true, nil
}

// emit writes an order event inside tx.
func emit(ctx context.Context, tx pgx.Tx, o *Order, typ string, extra map[string]any) error {
	payload := map[string]any{"orderId": o.ID, "eventId": o.EventID, "snapshotVersion": o.SnapshotVersion, "totalMinor": o.TotalMinor, "currency": o.Currency,
		// Step 10: what the roll-ups, the leaderboard and webhooks read (each recomputes from the order).
		"kind": o.Kind, "simulated": o.Rehearsal, "discountMinor": o.DiscountMinor}
	if o.Channel != nil {
		payload["channel"] = *o.Channel
	}
	if o.PromoterID != nil && o.AttrSource != nil {
		payload["attribution"] = map[string]any{"promoterId": *o.PromoterID, "source": *o.AttrSource}
	}
	for k, v := range extra {
		payload[k] = v
	}
	_, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: typ, OrganiserID: o.OrganiserID, EventID: o.EventID, Payload: payload})
	return err
}

// stateProblem is the answer for an action the order's state does not allow.
func stateProblem(state string) *apperr.Problem {
	if state == Expired {
		return apperr.New(http.StatusConflict, apperr.HoldExpired, "The hold ended and the tickets were released.", false).With("state", state)
	}
	return apperr.New(http.StatusConflict, apperr.OrderState, "The order cannot do that in its current state.", false).With("state", state)
}

// LoadManyTx reads orders with their lines (no history, no lock) in two queries (step 10: the
// roll-up applies many orders per transaction).
func LoadManyTx(ctx context.Context, tx pgx.Tx, ids []string) (map[string]*Order, error) {
	out := map[string]*Order{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, "select "+orderCols+" from sales.orders where id = any($1::uuid[])", ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out[o.ID] = o
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lr, err := tx.Query(ctx, `select order_id::text, line_no, product_id::text, qty, instance_id, price_step_index, unit_all_in_minor, unit_face_minor, unit_fan_fee_minor, unit_organiser_net_minor, unit_discount_minor, unit_is_ticket
		from sales.order_lines where order_id = any($1::uuid[]) order by order_id, line_no`, ids)
	if err != nil {
		return nil, err
	}
	defer lr.Close()
	for lr.Next() {
		var id string
		var l Line
		if err := lr.Scan(&id, &l.LineNo, &l.ProductID, &l.Qty, &l.Instance, &l.PriceStepIndex, &l.UnitAllInMinor, &l.UnitFaceMinor, &l.UnitFanFeeMinor, &l.UnitOrganiserNetMinor, &l.UnitDiscountMinor, &l.IsTicket); err != nil {
			return nil, err
		}
		if o := out[id]; o != nil {
			o.Lines = append(o.Lines, l)
		}
	}
	return out, lr.Err()
}
