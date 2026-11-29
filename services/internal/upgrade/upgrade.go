// Package upgrade moves a ticket to a better product the organiser offers as an upgrade (step 9,
// C7; design D9, Thin): the price is the target's current all-in price minus the ticket's face
// value (never below zero) plus the published upgrade fee, paid through the normal checkout as an
// upgrade order that holds one unit of the target. When the payment is confirmed, the ticket is
// reissued as the target product (new generation, name kept), its face value rises by the
// difference, and one unit of the original product goes back on sale.
package upgrade

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Problem codes.
const (
	CodeNoPath   = "EPS-UPGRADE-NONE"
	CodeSoldOut  = "EPS-UPGRADE-SOLD-OUT"
	CodeBlocked  = "EPS-UPGRADE-BLOCKED"
	CodeNoCharge = "EPS-UPGRADE-FREE"
)

var (
	startedC  = metrics.NewCounter("eps_upgrades_started_total", "Upgrade orders started (target unit held).")
	upgradedC = metrics.NewCounter("eps_upgrades_total", "Tickets upgraded (reissued as the target product).")
	refusedC  = metrics.NewCounter("eps_upgrades_refunded_total", "Upgrade payments refunded because the ticket could no longer change.")
)

// Service is upgrades.
type Service struct {
	Pool     *pgxpool.Pool
	Snaps    checkout.SnapshotSource
	Checkout *checkout.Service
	Tickets  *tickets.Service
	Returns  checkout.UnitReturner
	Log      *slog.Logger
	Now      func() time.Time

	returns sync.Map // order id -> the original unit's draws, from ApplyTx to After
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

// Price is what an upgrade costs (design D9): the target's current all-in price minus the ticket's
// face value, never below zero, plus the published fee. Difference is the part that raises the
// face value.
func Price(target *snapshot.Product, face, fee int64, now time.Time) (price, difference int64) {
	if target == nil || len(target.PriceSteps) == 0 {
		return 0, 0
	}
	allIn := target.PriceSteps[snapshot.ActiveStep(target.PriceSteps, now, 0)].AllInMinor
	difference = max(0, allIn-face)
	return difference + fee, difference
}

// Offers are the upgrades a ticket can take now (tickets.Service.Extras adds them): paths from its
// product whose target has stock, priced above zero, on a ticket that can change.
func (s *Service) Offers(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, it *tickets.Item) {
	if t.State != tickets.Valid || t.HolderKind != "account" {
		return
	}
	live, err := s.Snaps.Load(ctx, t.EventID)
	if err != nil || live == nil || live.Rehearsal || len(live.Rules.Upgrades) == 0 {
		return
	}
	paths := live.UpgradeFrom(t.ProductID)
	if len(paths) == 0 {
		return
	}
	if reason, err := resale.BlockedTx(ctx, tx, t, s.now()); err != nil || reason != "" {
		return
	}
	face := it.FaceMinor
	if face == 0 {
		if face, err = resale.FaceTx(ctx, tx, t.ID); err != nil {
			return
		}
	}
	caps := checkout.Capacities(live)
	for _, p := range paths {
		target := live.Product(p.ToProductID)
		if target == nil || !target.Visible || target.Type == "add_on" {
			continue
		}
		price, _ := Price(target, face, p.FeeMinor, s.now())
		if price <= 0 {
			continue
		}
		draws, err := checkout.DrawsOf(live, target, "")
		if err != nil && t.InstanceID != nil {
			draws, err = checkout.DrawsOf(live, target, *t.InstanceID)
		}
		if err != nil {
			continue
		}
		used, err := s.Checkout.Inv.Used(ctx, live.OrganiserID, live.EventID, draws)
		if errors.Is(err, checkout.ErrNotReady) {
			if s.Checkout.Rebuild(ctx, live.OrganiserID, live.EventID) == nil {
				used, err = s.Checkout.Inv.Used(ctx, live.OrganiserID, live.EventID, draws)
			}
		}
		if err != nil {
			continue
		}
		ok := true
		for _, in := range draws {
			if c, has := caps[in]; has && used[in] >= c {
				ok = false
			}
		}
		if ok {
			it.Upgrades = append(it.Upgrades, tickets.ItemUpgrade{ToProductID: target.ProductID, Name: target.Name, PriceMinor: price, FeeMinor: p.FeeMinor})
		}
	}
}

func instanceOf(t *tickets.Ticket) string {
	if t.InstanceID == nil {
		return ""
	}
	return *t.InstanceID
}

// Start holds one unit of the target product for the ticket's holder as an upgrade order, which
// they pay through the normal checkout. A target with no stock left is refused before any charge;
// so is a ticket on an unfinished plan, listed, in a transfer, suspended or already admitted.
func (s *Service) Start(ctx context.Context, b checkout.Buyer, ticketID, toProduct, locale string) (*checkout.Order, error) {
	if b.Kind != "account" || b.ID == "" || b.Sim != nil {
		return nil, problem(http.StatusUnauthorized, resale.CodeSignIn, "Sign in to your account to upgrade.")
	}
	org, err := s.Tickets.OrganiserOf(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	if locale != "en" {
		locale = "ro"
	}
	var o *checkout.Order
	reserved := ""
	var event string
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		t, err := tickets.LoadTx(ctx, tx, ticketID, true)
		if err != nil {
			return err
		}
		if t.HolderID != b.ID {
			return problem(http.StatusNotFound, tickets.CodeNotFound, "Ticket not found.")
		}
		event = t.EventID
		if reason, err := resale.BlockedTx(ctx, tx, t, s.now()); err != nil {
			return err
		} else if reason != "" {
			p := resale.BlockedProblem(reason)
			return problem(p.Status, CodeBlocked, p.Detail).With("reason", reason)
		}
		live, err := s.Snaps.Load(ctx, t.EventID)
		if errors.Is(err, snapshot.ErrNotFound) {
			return problem(http.StatusConflict, CodeNoPath, "This event is not on sale.")
		}
		if err != nil {
			return err
		}
		var path *snapshot.UpgradePath
		for _, p := range live.UpgradeFrom(t.ProductID) {
			if p.ToProductID == toProduct {
				pp := p
				path = &pp
			}
		}
		target := live.Product(toProduct)
		if path == nil || target == nil || !target.Visible || live.Rehearsal {
			return problem(http.StatusNotFound, CodeNoPath, "This upgrade is not offered.")
		}
		face, err := resale.FaceTx(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		now := s.now()
		price, diff := Price(target, face, path.FeeMinor, now)
		if price <= 0 {
			return problem(http.StatusConflict, CodeNoCharge, "This upgrade has nothing to pay.")
		}
		// The target's pool instances: its event pools, else the ticket's own day or slot.
		var inst *string
		draws, err := checkout.DrawsOf(live, target, "")
		if err != nil && t.InstanceID != nil {
			draws, err = checkout.DrawsOf(live, target, *t.InstanceID)
			inst = t.InstanceID
		}
		if err != nil {
			return problem(http.StatusConflict, CodeNoPath, "This upgrade is not available for this ticket's day.")
		}
		d := map[string]int64{}
		for _, in := range draws {
			d[in]++
		}
		id := uuid.NewString()
		deadline := now.Add(time.Duration(checkout.HoldMinutes(live.Rules)) * time.Minute).Truncate(time.Millisecond)
		hold := checkout.Hold{OrganiserID: org, EventID: t.EventID, ID: id, Draws: d, Deadline: deadline}
		caps := checkout.Capacities(live)
		err = s.Checkout.Inv.Reserve(ctx, hold, caps)
		if errors.Is(err, checkout.ErrNotReady) {
			if err := s.Checkout.Rebuild(ctx, org, t.EventID); err != nil {
				return err
			}
			err = s.Checkout.Inv.Reserve(ctx, hold, caps)
		}
		var short *checkout.ErrShort
		if errors.As(err, &short) {
			return problem(http.StatusConflict, CodeSoldOut, "The upgrade has just sold out.")
		}
		if err != nil {
			return err
		}
		reserved = id
		tid := t.ID
		o = &checkout.Order{ID: id, OrganiserID: org, EventID: t.EventID, SnapshotVersion: live.Version, BuyerKind: "account", BuyerID: b.ID, Locale: locale,
			Currency: live.Currency, State: checkout.Held, TotalMinor: price, FaceMinor: diff, FanFeeMinor: path.FeeMinor, OrganiserNetMinor: price, Draws: d,
			HoldExpiresAt: deadline, HoldBaseExpiresAt: deadline, HoldRef: id, PayPlan: "full", Answers: map[string]any{}, CreatedAt: now, Kind: checkout.KindUpgrade, TicketID: &tid,
			Lines: []checkout.Line{{LineNo: 1, ProductID: toProduct, Qty: 1, Instance: inst, UnitAllInMinor: price, UnitFaceMinor: diff, UnitFanFeeMinor: path.FeeMinor, UnitOrganiserNetMinor: price}}}
		if b.Email != "" {
			e := b.Email
			o.BuyerEmail = &e
		}
		if err := checkout.InsertOrderTx(ctx, tx, o, "upgrade hold"); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "orders_one_live_per_buyer" {
				return problem(http.StatusConflict, resale.CodeLiveOrder, "Finish or cancel your other order for this event first.")
			}
			return err
		}
		return nil
	})
	if err != nil {
		if reserved != "" {
			_, _ = s.Checkout.Inv.Release(context.WithoutCancel(ctx), org, event, reserved)
		}
		return nil, err
	}
	startedC.Inc()
	return s.Checkout.GetIn(ctx, org, o.ID)
}

// Special completes upgrade orders inside checkout.Complete.
type Special struct{ S *Service }

// CheckTx locks the ticket and says whether it can still be upgraded: still the buyer's, valid,
// not admitted, not listed or in a transfer, and not yet the target product.
func (sp Special) CheckTx(ctx context.Context, tx pgx.Tx, o *checkout.Order, ref string) (bool, string, error) {
	if o.TicketID == nil || len(o.Lines) != 1 {
		return false, CodeBlocked, nil
	}
	// Review 1: the difference and the fee in one payment (never an instalment deposit).
	if full, err := checkout.PaidInFullTx(ctx, tx, o, ref); err != nil {
		return false, "", err
	} else if !full {
		refusedC.Inc()
		return false, checkout.CodeNotPaidInFull, nil
	}
	t, err := tickets.LoadTx(ctx, tx, *o.TicketID, true)
	if err != nil {
		return false, "", err
	}
	if t.HolderID != o.BuyerID || t.State != tickets.Valid || t.ProductID == o.Lines[0].ProductID {
		refusedC.Inc()
		return false, CodeBlocked, nil
	}
	var admitted, listed, pending bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from sales.ticket_scans where ticket_id = $1 and result = 'admitted'),
		exists (select 1 from sales.resale_listings where ticket_id = $1 and state = 'listed'),
		exists (select 1 from sales.ticket_transfers where ticket_id = $1 and state = 'pending' and expires_at > now())`, t.ID).Scan(&admitted, &listed, &pending); err != nil {
		return false, "", err
	}
	if admitted || listed || pending {
		refusedC.Inc()
		return false, CodeBlocked, nil
	}
	return true, "", nil
}

// ApplyTx reissues the ticket as the target product (name kept), raises its face value by the
// difference, takes the original unit off its order's draws (so a rebuild from Postgres agrees)
// and issues the upgrade order. The unit goes back to the shop after commit (After).
func (sp Special) ApplyTx(ctx context.Context, tx pgx.Tx, o *checkout.Order, _ string) error {
	t, err := tickets.LoadTx(ctx, tx, *o.TicketID, true)
	if err != nil {
		return err
	}
	face, err := resale.FaceTx(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	newFace := face + o.Lines[0].UnitFaceMinor
	line := o.Lines[0]
	gen, err := tickets.ReissueTx(ctx, tx, t.ID, t.Generation, tickets.Change{Reason: "upgraded", ProductID: line.ProductID, InstanceID: line.Instance,
		SnapshotVersion: o.SnapshotVersion, FaceMinor: &newFace})
	if err != nil {
		return err
	}
	// The original unit's draws, from the ticket's own snapshot.
	ret, err := sp.originalDraws(ctx, t)
	if err != nil {
		return err
	}
	for in, q := range ret {
		if _, err := tx.Exec(ctx, `update sales.orders set draws = case when coalesce((draws->>$2::text)::bigint, 0) - $3::bigint > 0
			then jsonb_set(draws, array[$2::text], to_jsonb(coalesce((draws->>$2::text)::bigint, 0) - $3::bigint)) else draws - $2::text end where id = $1`, t.OrderID, in, q); err != nil {
			return err
		}
	}
	sp.S.returns.Store(o.ID, ret)
	if _, _, err := checkout.Transition(ctx, tx, o.ID, checkout.Issued, "ticket upgraded", ""); err != nil {
		return err
	}
	if _, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "order.issued", OrganiserID: o.OrganiserID, EventID: o.EventID,
		Payload: map[string]any{"orderId": o.ID, "eventId": o.EventID, "snapshotVersion": o.SnapshotVersion, "ticketIds": []string{t.ID}}}); err != nil {
		return err
	}
	_, err = outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "ticket.upgraded", OrganiserID: o.OrganiserID, EventID: o.EventID,
		Payload: map[string]any{"orderId": o.ID, "ticketId": t.ID, "from": t.ProductID, "to": line.ProductID, "generation": gen, "faceMinor": newFace, "returned": ret}})
	return err
}

func (sp Special) originalDraws(ctx context.Context, t *tickets.Ticket) (map[string]int64, error) {
	snap, err := sp.S.Snaps.LoadVersion(ctx, t.EventID, t.SnapshotVersion)
	if err != nil {
		return nil, err
	}
	p := snap.Product(t.ProductID)
	if p == nil {
		return map[string]int64{}, nil
	}
	draws, err := checkout.DrawsOf(snap, p, instanceOf(t))
	if err != nil {
		return map[string]int64{}, nil
	}
	out := map[string]int64{}
	for _, in := range draws {
		out[in]++
	}
	return out, nil
}

// After gives the original product's unit back to sale (once per upgrade order: the inventory
// keeps a marker per return). A process that stops between the commit and this step leaves the
// unit unsold until an operator corrects it: the counters only ever under-sell.
func (sp Special) After(ctx context.Context, o *checkout.Order) {
	upgradedC.Inc()
	v, ok := sp.S.returns.LoadAndDelete(o.ID)
	if !ok || sp.S.Returns == nil {
		return
	}
	if err := sp.S.Returns.ReturnUnits(ctx, o.OrganiserID, o.EventID, "up-"+o.ID, v.(map[string]int64)); err != nil {
		sp.S.log().Warn("upgrade: return of the original unit failed", "order", o.ID, "error", err.Error())
	}
}
