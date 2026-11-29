// Package waitlist is the waitlist that fills itself (step 9, E10; design D6, Thin): a signed-in
// fan joins a sold-out product's waitlist with a simulated pre-authorisation of its price (nothing
// is taken), and when a ticket of that product comes back through resale the worker holds it for
// the first fan in line, captures their pre-authorisation for the listing price (never more than
// authorised, never after the window the fan agreed to) and the ticket is reissued to them through
// the resale order's normal completion. A capture that fails removes that fan with a notice and the
// next one is tried. Leaving voids the pre-authorisation.
package waitlist

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Problem codes.
const (
	CodeNotSoldOut  = "EPS-WAITLIST-NOT-SOLD-OUT"
	CodeOff         = "EPS-WAITLIST-OFF"
	CodeDeclined    = "EPS-WAITLIST-AUTH-DECLINED"
	CodeJoined      = "EPS-WAITLIST-JOINED"
	CodeNotFound    = "EPS-WAITLIST-NOT-FOUND"
	CodeUnavailable = "EPS-PAY-PROVIDERS-BUSY"
)

// Window is how long a waitlist place (its pre-authorisation) lasts, at most; it also ends when
// resale closes.
const Window = 7 * 24 * time.Hour

// AllocationHold is how long the worker holds a ticket for the fan it is charging.
const AllocationHold = 2 * time.Minute

var (
	joinedC      = metrics.NewCounter("eps_waitlist_joined_total", "Fans who joined a waitlist (pre-authorisation held).")
	leftC        = metrics.NewCounter("eps_waitlist_left_total", "Fans who left a waitlist (pre-authorisation voided).")
	allocatedC   = metrics.NewCounter("eps_waitlist_allocated_total", "Tickets a waitlist gave to a waiting fan.")
	captureFailC = metrics.NewCounter("eps_waitlist_capture_failed_total", "Waitlist captures that failed (the fan was removed).")
	expiredC     = metrics.NewCounter("eps_waitlist_expired_total", "Waitlist places that reached the end of their window.")
	releasedC    = metrics.NewCounter("eps_waitlist_listings_released_total", "Listings the waitlist could not place, put on the shop.")
)

// Service is the waitlist.
type Service struct {
	Pool      *pgxpool.Pool
	Snaps     checkout.SnapshotSource
	Checkout  *checkout.Service
	Resale    *resale.Service
	Providers map[string]payments.Authoriser
	// Preferred is the provider tried first (A).
	Preferred string
	Log       *slog.Logger
	Now       func() time.Time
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

func problem(status int, code, msg string) *apperr.Problem {
	return apperr.New(status, code, msg, false)
}

// Entry is a fan's place on a waitlist.
type Entry struct {
	ID              string    `json:"id"`
	EventID         string    `json:"eventId"`
	ProductID       string    `json:"productId"`
	Instance        *string   `json:"instance,omitempty"`
	State           string    `json:"state"`
	Position        int       `json:"position"`
	AuthorisedMinor int64     `json:"authorisedMinor"`
	Currency        string    `json:"currency"`
	WindowEndsAt    time.Time `json:"windowEndsAt"`
	Reason          *string   `json:"reason,omitempty"`
	OrderID         *string   `json:"orderId,omitempty"`
	TicketID        *string   `json:"ticketId,omitempty"`
}

// JoinRequest joins a waitlist; Outcome is the simulated card's answer.
type JoinRequest struct {
	EventID   string
	ProductID string
	Instance  string
	Outcome   string
}

// soldOut says whether a product has nothing left to buy now (every unit sold or held on some pool
// instance it draws on).
func (s *Service) soldOut(ctx context.Context, live *snapshot.Snapshot, p *snapshot.Product, instance string) (bool, error) {
	draws, err := checkout.DrawsOf(live, p, instance)
	if err != nil {
		return false, err
	}
	caps := checkout.Capacities(live)
	used, err := s.Checkout.Inv.Used(ctx, live.OrganiserID, live.EventID, draws)
	if errors.Is(err, checkout.ErrNotReady) {
		// The counters are not loaded yet (first use, or after a Redis loss): load them first.
		if err := s.Checkout.Rebuild(ctx, live.OrganiserID, live.EventID); err != nil {
			return false, err
		}
		used, err = s.Checkout.Inv.Used(ctx, live.OrganiserID, live.EventID, draws)
	}
	if err != nil {
		return false, err
	}
	for _, in := range draws {
		if c, ok := caps[in]; ok && used[in] >= c {
			return true, nil
		}
	}
	return false, nil
}

// Join puts a signed-in fan on a sold-out product's waitlist: the product's current all-in price is
// pre-authorised on a simulated provider (nothing taken) for the window the fan agrees to (7 days,
// never after resale closes). A refused authorisation adds nobody. The fan's cap per person is
// checked now and again when a ticket is given.
func (s *Service) Join(ctx context.Context, b checkout.Buyer, req JoinRequest) (*Entry, error) {
	if b.Kind != "account" || b.ID == "" || b.Sim != nil {
		return nil, problem(http.StatusUnauthorized, resale.CodeSignIn, "Sign in to your account to join the waitlist.")
	}
	if _, err := uuid.Parse(req.EventID); err != nil {
		return nil, problem(http.StatusBadRequest, "invalid_request", "eventId must be a uuid")
	}
	switch req.Outcome {
	case "":
		req.Outcome = "approve"
	case "approve", "decline", "capture_fails":
	default:
		return nil, problem(http.StatusBadRequest, "invalid_request", "outcome is approve, decline or capture_fails (simulated)")
	}
	live, rule, err := s.Resale.Policy(ctx, req.EventID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if p := resale.OpenProblem(live, rule, now); p != nil {
		return nil, problem(http.StatusConflict, CodeOff, "The waitlist is not available for this event.")
	}
	p := live.Product(req.ProductID)
	if p == nil || !p.Visible || p.Type == "add_on" || len(p.PriceSteps) == 0 {
		return nil, problem(http.StatusNotFound, CodeOff, "This product has no waitlist.")
	}
	if out, err := s.soldOut(ctx, live, p, req.Instance); err != nil {
		var pe *apperr.Problem
		if errors.As(err, &pe) {
			return nil, pe
		}
		if errors.Is(err, checkout.ErrNotReady) {
			return nil, err
		}
		return nil, problem(http.StatusUnprocessableEntity, "invalid_request", err.Error())
	} else if !out {
		return nil, problem(http.StatusConflict, CodeNotSoldOut, "This product is not sold out: buy it in the shop.")
	}
	identity := ""
	if s.Resale.Caps != nil {
		maxAcct := 0
		if live.Rules.MaxPerAccount != nil {
			maxAcct = *live.Rules.MaxPerAccount
		}
		if identity, _, _, err = s.Resale.Caps.CapForOne(ctx, live.OrganiserID, req.EventID, b, maxAcct); err != nil {
			return nil, err
		}
	}
	price := p.PriceSteps[snapshot.ActiveStep(p.PriceSteps, now, 0)].AllInMinor
	_, closes := rule.Open(now)
	ends := now.Add(Window)
	if !closes.IsZero() && closes.Before(ends) {
		ends = closes
	}
	org := live.OrganiserID
	var inst *string
	if req.Instance != "" {
		inst = &req.Instance
	}
	// One place per fan per product: an existing one is returned.
	if e, err := s.mine(ctx, org, b.ID, req.EventID, req.ProductID, inst); err != nil {
		return nil, err
	} else if e != nil {
		return e, nil
	}
	id := uuid.NewString()
	order := []string{s.Preferred, "a", "b"}
	var auth payments.Authorisation
	var provider string
	for _, pid := range order {
		pr := s.Providers[pid]
		if pr == nil || pid == provider {
			continue
		}
		auth, err = pr.Authorise(ctx, payments.AuthRequest{Merchant: org, AmountMinor: price, Currency: live.Currency, IdempotencyKey: "wl-" + id,
			Outcome: req.Outcome, ExpiresInSecs: int64(ends.Sub(now) / time.Second)})
		provider = pid
		if errors.Is(err, payments.ErrUnavailable) {
			continue
		}
		break
	}
	if err != nil {
		return nil, problem(http.StatusServiceUnavailable, CodeUnavailable, "The payment providers are busy. Try again in a moment.")
	}
	if auth.Status != "authorised" {
		return nil, problem(http.StatusPaymentRequired, CodeDeclined, "The card was not authorised. Try another method.").With("reason", auth.DeclineReason)
	}
	if auth.ExpiresAt.Before(ends) {
		ends = auth.ExpiresAt
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into sales.waitlist_entries (id, organiser_id, event_id, product_id, instance_id, fan_id, cap_identity, provider, auth_id,
			authorised_minor, currency, window_ends_at, state) values ($1, $2, $3, $4, $5, $6, nullif($7, ''), $8, $9, $10, $11, $12, 'waiting')`,
			id, org, req.EventID, req.ProductID, inst, b.ID, identity, provider, auth.ID, price, live.Currency, ends)
		return err
	})
	if err != nil {
		_, _ = s.Providers[provider].Void(context.WithoutCancel(ctx), auth.ID)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return s.mine(ctx, org, b.ID, req.EventID, req.ProductID, inst)
		}
		return nil, err
	}
	joinedC.Inc()
	s.log().Info("waitlist joined", "organiser", org, "entry", id)
	return s.mine(ctx, org, b.ID, req.EventID, req.ProductID, inst)
}

const entryCols = `w.id::text, w.event_id::text, w.product_id::text, w.instance_id, w.state, w.authorised_minor, w.currency, w.window_ends_at, w.reason, w.order_id::text`

func scanEntry(r pgx.Row) (*Entry, error) {
	var e Entry
	err := r.Scan(&e.ID, &e.EventID, &e.ProductID, &e.Instance, &e.State, &e.AuthorisedMinor, &e.Currency, &e.WindowEndsAt, &e.Reason, &e.OrderID)
	return &e, err
}

// positionTx is the entry's place in line (1 = next): entries not flagged by bot defence first,
// then by join time.
func positionTx(ctx context.Context, tx pgx.Tx, id string) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `select count(*) + 1 from sales.waitlist_entries o, sales.waitlist_entries w where w.id = $1 and w.state = 'waiting'
		and o.event_id = w.event_id and o.product_id = w.product_id and coalesce(o.instance_id, '') = coalesce(w.instance_id, '') and o.state in ('waiting', 'allocating')
		and o.id <> w.id and (o.flagged, o.created_at, o.id) < (w.flagged, w.created_at, w.id)`, id).Scan(&n)
	return n, err
}

// mine is the fan's latest place for a product (nil when none).
func (s *Service) mine(ctx context.Context, org, fan, event, product string, inst *string) (*Entry, error) {
	var e *Entry
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		e, err = scanEntry(tx.QueryRow(ctx, `select `+entryCols+` from sales.waitlist_entries w where w.fan_id = $1 and w.event_id = $2 and w.product_id = $3
			and coalesce(w.instance_id, '') = coalesce($4, '') order by (w.state in ('waiting', 'allocating')) desc, w.created_at desc limit 1`, fan, event, product, inst))
		if errors.Is(err, pgx.ErrNoRows) {
			e = nil
			return nil
		}
		if err != nil {
			return err
		}
		if e.State == "waiting" {
			e.Position, err = positionTx(ctx, tx, e.ID)
		}
		if e.State == "allocated" {
			var t *string
			_ = tx.QueryRow(ctx, "select ticket_id::text from sales.orders where id = $1", e.OrderID).Scan(&t)
			e.TicketID = t
		}
		return err
	})
	return e, err
}

// Mine is the fan's place on a product's waitlist (nil when they never joined).
func (s *Service) Mine(ctx context.Context, b checkout.Buyer, eventID, productID, instance string) (*Entry, error) {
	if b.Kind != "account" || b.ID == "" {
		return nil, nil
	}
	live, err := s.Snaps.Load(ctx, eventID)
	if err != nil {
		if errors.Is(err, snapshot.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var inst *string
	if instance != "" {
		inst = &instance
	}
	return s.mine(ctx, live.OrganiserID, b.ID, eventID, productID, inst)
}

// Leave takes the fan off a waitlist before they are given a ticket and voids the
// pre-authorisation; everyone behind moves up one place.
func (s *Service) Leave(ctx context.Context, b checkout.Buyer, eventID, entryID string) (*Entry, error) {
	if b.Kind != "account" || b.ID == "" {
		return nil, problem(http.StatusUnauthorized, resale.CodeSignIn, "Sign in to your account.")
	}
	live, err := s.Snaps.Load(ctx, eventID)
	if err != nil {
		return nil, problem(http.StatusNotFound, CodeNotFound, "Waitlist place not found.")
	}
	org := live.OrganiserID
	var provider, auth, product string
	var inst *string
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var state string
		err := tx.QueryRow(ctx, "select state, provider, auth_id, product_id::text, instance_id from sales.waitlist_entries where id = $1 and fan_id = $2 for update", entryID, b.ID).
			Scan(&state, &provider, &auth, &product, &inst)
		if errors.Is(err, pgx.ErrNoRows) {
			return problem(http.StatusNotFound, CodeNotFound, "Waitlist place not found.")
		}
		if err != nil {
			return err
		}
		if state != "waiting" {
			return problem(http.StatusConflict, "EPS-WAITLIST-STATE", "This place can no longer be left (a ticket is being given to you, or it ended).").With("state", state)
		}
		_, err = tx.Exec(ctx, "update sales.waitlist_entries set state = 'left', reason = 'left', ended_at = now(), updated_at = now() where id = $1", entryID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if pr := s.Providers[provider]; pr != nil {
		if _, err := pr.Void(context.WithoutCancel(ctx), auth); err != nil {
			s.log().Warn("waitlist void failed", "entry", entryID, "error", err.Error())
		}
	}
	leftC.Inc()
	return s.mine(ctx, org, b.ID, eventID, product, inst)
}
