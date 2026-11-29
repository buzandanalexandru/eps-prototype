package squad

import (
	"context"
	"encoding/json"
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
	"github.com/buzandanalexandru/eps-prototype/services/internal/idem"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// CreateRequest starts a squad.
type CreateRequest struct {
	EventID    string `json:"eventId"`
	Version    int    `json:"version"`
	ProductID  string `json:"productId"`
	Instance   string `json:"instance,omitempty"`
	Size       int    `json:"size"`
	LeaderName string `json:"leaderName"`
	Locale     string `json:"locale"`
}

// Created is a new squad: its view for the leader and the leader's own order (seat 1), which the
// leader pays first.
type Created struct {
	Squad         *View  `json:"squad"`
	LeaderOrderID string `json:"leaderOrderId"`
}

type stored struct {
	SquadID string          `json:"squadId,omitempty"`
	Problem *apperr.Problem `json:"problem,omitempty"`
}

// Window is a snapshot's squad window in minutes (10 to 2,880; 30 when unset), or 0 when squad
// buy is off.
func Window(live *snapshot.Snapshot) int {
	if live == nil || live.Rehearsal || live.Rules.Squad == nil || !live.Rules.Squad.Enabled {
		return 0
	}
	w := live.Rules.Squad.WindowMinutes
	if w == 0 {
		w = DefaultWindow
	}
	return min(max(w, 10), 2880)
}

func off() *apperr.Problem {
	return problem(http.StatusUnprocessableEntity, apperr.SquadOff, "Squad buy is not offered for this event.")
}

func invalid(detail string) *apperr.Problem {
	return problem(http.StatusUnprocessableEntity, apperr.SquadInvalid, detail)
}

// Create starts a squad (design D1, D2): N one-unit holds taken together under the leader's pass
// and caps, the leader's own order (seat 1) to pay first, and N-1 seats with links. A repeat with
// the same idempotency key returns the same squad.
func (s *Service) Create(ctx context.Context, b checkout.Buyer, req CreateRequest, idemKey string) (*Created, error) {
	if b.ID == "" || (b.Kind != "account" && b.Kind != "guest") {
		return nil, apperr.New(http.StatusUnauthorized, apperr.Forbidden, "A buyer is required.", false)
	}
	if b.Sim != nil {
		return nil, checkout.SimRefused()
	}
	if _, err := uuid.Parse(req.EventID); err != nil {
		return nil, invalid("eventId must be a uuid")
	}
	if _, err := uuid.Parse(req.ProductID); err != nil {
		return nil, invalid("productId must be a uuid")
	}
	if req.Size < MinSize || req.Size > MaxSize {
		return nil, invalid(fmt.Sprintf("A squad has %d to %d people.", MinSize, MaxSize)).With("min", MinSize).With("max", MaxSize)
	}
	name, ok := cleanName(req.LeaderName)
	if !ok {
		return nil, invalid("Give a first name or initials of 1 to 40 characters.").With("field", "leaderName")
	}
	live, err := s.Checkout.Snaps.Load(ctx, req.EventID)
	if errors.Is(err, snapshot.ErrNotFound) {
		return nil, apperr.New(http.StatusNotFound, apperr.EventOffSale, "This event is not on sale.", false)
	}
	if err != nil {
		return nil, err
	}
	if Window(live) == 0 {
		return nil, off()
	}
	org := live.OrganiserID
	scope := "squads:" + b.ID
	if idemKey != "" {
		replay, err := idem.Begin(ctx, s.Pool, org, scope, idemKey, idem.Hash(req))
		switch {
		case errors.Is(err, idem.ErrMismatch):
			return nil, apperr.New(http.StatusUnprocessableEntity, apperr.IdempotencyMismatch, "This Idempotency-Key was used for another request.", false)
		case errors.Is(err, idem.ErrInProgress):
			return nil, apperr.New(http.StatusConflict, apperr.InProgress, "The same request is still running.", true)
		case errors.Is(err, idem.ErrBadKey):
			return nil, invalid(err.Error())
		case err != nil:
			return nil, err
		}
		if replay != nil {
			var st stored
			_ = json.Unmarshal(replay.Response, &st)
			if st.Problem != nil {
				return nil, st.Problem
			}
			return s.created(ctx, b, org, st.SquadID)
		}
	}
	out, err := s.create(ctx, b, req, name, live)
	if idemKey != "" {
		var p *apperr.Problem
		switch {
		case err == nil:
			_ = idem.Finish(ctx, s.Pool, org, scope, idemKey, http.StatusCreated, stored{SquadID: out.Squad.ID})
		case errors.As(err, &p) && !p.Retryable && p.Code != apperr.HoldSoldOut && p.Code != apperr.SquadShort:
			_ = idem.Finish(ctx, s.Pool, org, scope, idemKey, p.Status, stored{Problem: p})
		default:
			idem.Abort(ctx, s.Pool, org, scope, idemKey)
		}
	}
	return out, err
}

func (s *Service) created(ctx context.Context, b checkout.Buyer, org, id string) (*Created, error) {
	v, err := s.View(ctx, b, id)
	if err != nil {
		return nil, err
	}
	return &Created{Squad: v, LeaderOrderID: v.LeaderOrderID}, nil
}

func (s *Service) create(ctx context.Context, b checkout.Buyer, req CreateRequest, name string, live *snapshot.Snapshot) (*Created, error) {
	org := live.OrganiserID
	if id, err := s.Checkout.LiveOrderOf(ctx, org, req.EventID, b.ID); err != nil {
		return nil, err
	} else if id != "" {
		return nil, problem(http.StatusConflict, apperr.SquadOrderOpen, "Finish or cancel your order in progress for this event first.").With("orderId", id)
	}
	if req.Version < 1 || req.Version > live.Version {
		return nil, invalid("unknown snapshot version")
	}
	line, draws, p, err := s.Checkout.SquadUnit(ctx, live, req.ProductID, req.Instance)
	if err != nil {
		return nil, err
	}
	n := req.Size
	if p.MaxPerOrder > 0 && n > p.MaxPerOrder {
		return nil, apperr.New(http.StatusUnprocessableEntity, apperr.HoldLimit, fmt.Sprintf("At most %d per order.", p.MaxPerOrder), false).With("max", p.MaxPerOrder).With("productId", p.ProductID)
	}
	if req.Version != live.Version {
		return nil, apperr.New(http.StatusUnprocessableEntity, apperr.PricesChanged, "Prices changed, please review.", true).
			With("version", live.Version).With("totalMinor", line.UnitAllInMinor*int64(n)).With("currency", live.Currency)
	}
	// Step 9: a product a lottery holds is sold only to its winners, one by one with their code:
	// never through a squad.
	if s.Checkout.Access != nil {
		if held, err := s.Checkout.Access.HeldBy(ctx, org, req.EventID, req.ProductID, req.Instance); err != nil {
			return nil, err
		} else if held != "" {
			return nil, apperr.New(http.StatusForbidden, "EPS-LOTTERY-CODE-REQUIRED", "This ticket is sold by lottery: winners buy it with their access code.", false).With("lotteryId", held)
		}
	}
	squadID := uuid.NewString()
	orderIDs := make([]string, n)
	for i := range orderIDs {
		orderIDs[i] = uuid.NewString()
	}
	leaderOrder := orderIDs[0]
	maxAcct := 0
	if live.Rules.MaxPerAccount != nil {
		maxAcct = *live.Rules.MaxPerAccount
	}
	holdMinutes := checkout.HoldMinutes(live.Rules)
	// The leader's pass, the cap per order (the squad's size) and the cap per person: every seat
	// counts against the leader until a friend pays it (design D4), one cap entry per seat.
	var gate *checkout.GateResult
	if s.Gate != nil {
		g, err := s.Gate.BeforeHold(ctx, checkout.GateHold{Buyer: b, Org: org, EventID: req.EventID, OrderID: leaderOrder, Tickets: n, MaxPerAccount: maxAcct, HoldMinutes: holdMinutes, Entries: orderIDs})
		if err != nil {
			return nil, err
		}
		gate = g
		if g != nil && g.HoldMinutes >= checkout.MinHoldMinutes && g.HoldMinutes <= checkout.MaxHoldMinutes {
			holdMinutes = g.HoldMinutes
		}
	}
	if gate == nil && maxAcct > 0 {
		have, err := s.Checkout.TicketsOf(ctx, org, req.EventID, b.ID, live)
		if err != nil {
			return nil, err
		}
		if have+n > maxAcct {
			return nil, apperr.New(http.StatusUnprocessableEntity, apperr.CapReached, fmt.Sprintf("At most %d tickets per person for this event.", maxAcct), false).
				With("max", maxAcct).With("left", max(0, maxAcct-have))
		}
	}
	now := s.now()
	leaderDeadline := now.Add(time.Duration(holdMinutes) * time.Minute).Truncate(time.Millisecond)
	seatDeadline := checkout.SquadHoldDeadline(leaderDeadline).Truncate(time.Millisecond)
	if gate != nil && gate.Taken != nil {
		if err := gate.Taken(ctx, seatDeadline.Add(checkout.AttemptLimit+checkout.HoldGrace)); err != nil {
			return nil, err
		}
	}
	undoGate := func() {
		if gate != nil && gate.Undo != nil {
			gate.Undo(context.WithoutCancel(ctx))
		}
	}
	holds := make([]checkout.Hold, n)
	for i, id := range orderIDs {
		dl := seatDeadline
		if i == 0 {
			dl = leaderDeadline
		}
		holds[i] = checkout.Hold{OrganiserID: org, EventID: req.EventID, ID: id, Draws: draws, Deadline: dl}
	}
	taken, err := s.Checkout.ReserveSeats(ctx, live, holds)
	if err != nil {
		undoGate()
		var short *checkout.ErrShort
		if errors.As(err, &short) {
			if taken < MinSize {
				return nil, apperr.New(http.StatusConflict, apperr.HoldSoldOut, "Not enough tickets left.", false).With("productId", req.ProductID).With("left", taken)
			}
			return nil, apperr.New(http.StatusConflict, apperr.SquadShort, fmt.Sprintf("Only %d are left.", taken), false).With("left", taken).With("productId", req.ProductID)
		}
		return nil, err
	}
	locale := req.Locale
	if locale != "en" {
		locale = "ro"
	}
	var saleID *string
	if gate != nil && gate.SaleID != "" {
		v := gate.SaleID
		saleID = &v
	}
	window := Window(live)
	if gate != nil && gate.QueueOn && window > QueuedWindowMax {
		window = QueuedWindowMax // a waiting room's stock is not held for hours (review D-d)
	}
	sq := &Squad{ID: squadID, OrganiserID: org, EventID: req.EventID, SnapshotVersion: live.Version, SaleID: saleID, ProductID: req.ProductID, Size: n,
		LeaderKind: b.Kind, LeaderID: b.ID, LeaderName: &name, State: Forming, WindowMinutes: window, Deadline: leaderDeadline,
		UnitAllInMinor: line.UnitAllInMinor, Currency: live.Currency, Locale: locale, CreatedAt: now}
	if req.Instance != "" {
		v := req.Instance
		sq.Instance = &v
	}
	orders := make([]*checkout.Order, n)
	for i, id := range orderIDs {
		ln := line
		o := &checkout.Order{ID: id, OrganiserID: org, EventID: req.EventID, SnapshotVersion: live.Version, BuyerKind: "guest", BuyerID: placeholder(squadID, i+1), Locale: locale,
			Currency: live.Currency, State: checkout.Held, TotalMinor: line.UnitAllInMinor, FaceMinor: line.UnitFaceMinor, FanFeeMinor: line.UnitFanFeeMinor,
			OrganiserNetMinor: line.UnitOrganiserNetMinor, Draws: draws, HoldExpiresAt: seatDeadline, HoldRef: id, PayPlan: "full", Answers: map[string]any{},
			CreatedAt: now, Lines: []checkout.Line{ln}, SaleID: saleID, SquadID: &squadID}
		if i == 0 {
			// The leader's own order: their pass, their cap (one ticket on payment), their code.
			o.BuyerKind, o.BuyerID, o.HoldExpiresAt = b.Kind, b.ID, leaderDeadline
			if b.Kind == "account" && b.Email != "" {
				e := strings.ToLower(strings.TrimSpace(b.Email))
				o.BuyerEmail = &e
			}
			if gate != nil {
				if gate.PassQID != "" {
					q := gate.PassQID
					o.PassQID = &q
				}
				if gate.CapIdentity != "" {
					ci, cp, ct := gate.CapIdentity, gate.CapPerPerson, 1
					o.CapIdentity, o.CapPerPerson, o.CapTickets = &ci, &cp, &ct
				}
				o.OTPRequired = gate.OTPRequired
			}
		}
		orders[i] = o
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		// One live squad per leader per sale moment, or per event without sale moments (review D-d),
		// decided under a per-leader lock.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended('squad-leader:' || $1 || ':' || $2, 0))", req.EventID, b.ID); err != nil {
			return err
		}
		var other *string
		if err := tx.QueryRow(ctx, `select id::text from sales.squads where event_id = $1 and leader_id = $2 and state in ('forming', 'active')
			and sale_id is not distinct from $3::uuid limit 1`, req.EventID, b.ID, saleID).Scan(&other); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if other != nil {
			return problem(http.StatusConflict, apperr.SquadLive, "You already lead a squad for this sale.").With("squadId", *other)
		}
		if _, err := tx.Exec(ctx, `insert into sales.squads (id, organiser_id, event_id, snapshot_version, sale_id, product_id, instance_id, size, leader_kind, leader_id, leader_name,
			state, window_minutes, deadline, check_at, unit_all_in_minor, currency, locale, created_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'forming', $12, $13, $13, $14, $15, $16, $17)`,
			sq.ID, org, sq.EventID, sq.SnapshotVersion, sq.SaleID, sq.ProductID, sq.Instance, n, b.Kind, b.ID, name, sq.WindowMinutes, leaderDeadline,
			sq.UnitAllInMinor, sq.Currency, locale, now); err != nil {
			return err
		}
		for i, o := range orders {
			if err := checkout.InsertOrderTx(ctx, tx, o, "squad hold"); err != nil {
				return err
			}
			var hash []byte
			if i > 0 {
				hash = hashToken(s.tokenFor(squadID, i+1, 1))
			}
			var payer, display *string
			if i == 0 {
				payer, display = &b.ID, &name
			}
			if _, err := tx.Exec(ctx, `insert into sales.squad_seats (organiser_id, squad_id, seat_no, hold_ref, order_id, token_hash, payer_id, display_name)
				values ($1, $2, $3, $4, $5, $6, $7, $8)`, org, squadID, i+1, o.HoldRef, o.ID, hash, payer, display); err != nil {
				return err
			}
		}
		return emitTx(ctx, tx, sq, "squad.created", nil)
	})
	if err != nil {
		s.Checkout.ReleaseSeatHolds(ctx, holds)
		undoGate()
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "orders_one_live_per_buyer" {
			other, _ := s.Checkout.LiveOrderOf(ctx, org, req.EventID, b.ID)
			return nil, problem(http.StatusConflict, apperr.SquadOrderOpen, "Finish or cancel your order in progress for this event first.").With("orderId", other)
		}
		return nil, err
	}
	squadsCreated.Inc()
	s.log().Info("squad created", "squad", squadID, "event", req.EventID, "size", n, "window", window)
	v, err := s.View(ctx, b, squadID)
	if err != nil {
		return nil, err
	}
	return &Created{Squad: v, LeaderOrderID: leaderOrder}, nil
}
