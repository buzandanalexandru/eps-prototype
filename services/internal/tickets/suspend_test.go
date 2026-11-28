package tickets_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// planFor gives an issued order an active plan with part 1 being charged.
func (x *env) planFor(t *testing.T, o *checkout.Order) string {
	t.Helper()
	ctx := context.Background()
	var plan string
	if err := x.Pool.QueryRow(ctx, `insert into sales.instalment_plans (organiser_id, order_id, state, deposit_minor, total_minor) values ($1, $2, 'active', 1000, 55248) returning id::text`, o.OrganiserID, o.ID).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Pool.Exec(ctx, `insert into sales.instalment_parts (organiser_id, plan_id, n, due_on, amount_minor, state) values ($1, $2, 1, current_date, 27124, 'charging')`, o.OrganiserID, plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

// partResult records a charge outcome with step 4's real PartResultTx and returns the event it wrote.
func (x *env) partResult(t *testing.T, org, plan string, ok bool) outbox.Envelope {
	t.Helper()
	ctx := context.Background()
	if err := db.WithTx(ctx, x.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return checkout.PartResultTx(ctx, tx, org, plan, 1, ok, x.now)
	}); err != nil {
		t.Fatal(err)
	}
	var e outbox.Envelope
	if err := x.Pool.QueryRow(ctx, `select id::text, type, organiser_id::text, coalesce(event_id::text, ''), payload from sales.outbox
		where type like 'order.instalment_%' order by seq desc limit 1`).Scan(&e.ID, &e.Type, &e.OrganiserID, &e.EventID, &e.Payload); err != nil {
		t.Fatal(err)
	}
	return e
}

// Scenarios "Plan goes overdue" and "Overdue amount paid", driven by the real events (review D-a,
// regression of repro_suspend_test.go: the overdue event carried no order and was ignored).
func TestRealOverdueEventSuspendsAndPayingLifts(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	b := salestest.Buyer()
	o, list := x.issued(t, b, ga(1))
	plan := x.planFor(t, o)
	ev := x.partResult(t, o.OrganiserID, plan, false)
	if orderIDIn(ev) != o.ID || ev.EventID != o.EventID {
		t.Fatalf("overdue event %s carries no order/event", ev.Payload)
	}
	if err := x.svc.HandleEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if s := x.ticketsOf(t, o.OrganiserID, o.ID)[0].State; s != "suspended" {
		t.Fatalf("state %s after the real overdue event, want suspended", s)
	}
	_, err := x.svc.CodesFor(ctx, holder(b), list[0].ID)
	var p *apperr.Problem
	if !errors.As(err, &p) || p.Code != tickets.CodeSuspended {
		t.Fatalf("codes while overdue: %v", err)
	}
	ev1, err := x.svc.TicketFor(ctx, holder(b), list[0].ID)
	if err != nil || ev1.Items[0].Overdue == nil || ev1.Items[0].Overdue.AmountMinor != 27124 {
		t.Fatalf("ticket view while overdue: %+v %v", ev1, err)
	}
	if n := x.count(t, "select count(*) from sales.door_feed where ticket_id = $1 and kind = 'suspended'", list[0].ID); n != 1 {
		t.Fatalf("%d suspensions in the feed", n)
	}
	// Paid: the real paid event lifts it.
	if err := x.svc.HandleEvent(ctx, x.partResult(t, o.OrganiserID, plan, true)); err != nil {
		t.Fatal(err)
	}
	if n := x.count(t, "select count(*) from sales.door_feed where ticket_id = $1 and kind = 'lifted'", list[0].ID); n != 1 {
		t.Fatalf("%d lifts in the feed", n)
	}
	if c, err := x.svc.CodesFor(ctx, holder(b), list[0].ID); err != nil || len(c.Codes) == 0 {
		t.Fatalf("codes after paying: %v", err)
	}
}

// An event already in the stream from before the payload carried the order is resolved through
// its plan; a lift arriving after the order was cancelled never revives its tickets.
func TestLegacyPlanEventAndNoLiftAfterCancel(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	o, _ := x.issued(t, salestest.Buyer(), ga(1))
	plan := x.planFor(t, o)
	x.partResult(t, o.OrganiserID, plan, false)
	legacy := outbox.Envelope{ID: "legacy-" + plan, Type: "order.instalment_overdue", OrganiserID: o.OrganiserID, Payload: []byte(`{"planId":"` + plan + `","part":1}`)}
	if err := x.svc.HandleEvent(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if s := x.ticketsOf(t, o.OrganiserID, o.ID)[0].State; s != "suspended" {
		t.Fatalf("legacy event: state %s, want suspended", s)
	}
	// The plan defaults: the order is cancelled; a late "paid" event must not lift anything.
	if _, err := x.Pool.Exec(ctx, "update sales.orders set state = 'cancelled' where id = $1", o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Pool.Exec(ctx, "update sales.instalment_parts set state = 'paid' where plan_id = $1", plan); err != nil {
		t.Fatal(err)
	}
	if err := x.svc.HandleEvent(ctx, outbox.Envelope{ID: "late", Type: "order.instalment_paid", OrganiserID: o.OrganiserID, Payload: []byte(`{"orderId":"` + o.ID + `","planId":"` + plan + `"}`)}); err != nil {
		t.Fatal(err)
	}
	if s := x.ticketsOf(t, o.OrganiserID, o.ID)[0].State; s != "cancelled" {
		t.Fatalf("after cancel + late paid: %s, want cancelled", s)
	}
}

// The wallet's compensation (corr M5): an order issued before its stock could be committed is
// refunded and its tickets cancelled.
func TestRefundOfIssuedOrderCancelsTickets(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	o, _ := x.issued(t, salestest.Buyer(), ga(1))
	if err := db.WithTx(ctx, x.Pool, db.RoleCore, o.OrganiserID, func(tx pgx.Tx) error {
		cur, err := checkout.LoadTx(ctx, tx, o.ID, true)
		if err != nil {
			return err
		}
		return checkout.RefundPaidTx(ctx, tx, cur, "EPS-HOLD-SOLD-OUT")
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := x.Svc.GetIn(ctx, o.OrganiserID, o.ID)
	if got.State != checkout.Refunded {
		t.Fatalf("order %s, want refunded", got.State)
	}
	if err := x.svc.HandleEvent(ctx, outbox.Envelope{ID: "r", Type: "order.refunded", OrganiserID: o.OrganiserID, Payload: []byte(`{"orderId":"` + o.ID + `"}`)}); err != nil {
		t.Fatal(err)
	}
	if s := x.ticketsOf(t, o.OrganiserID, o.ID)[0].State; s != "cancelled" {
		t.Fatalf("tickets %s after the refund, want cancelled", s)
	}
}

func orderIDIn(e outbox.Envelope) string {
	var p struct {
		OrderID string `json:"orderId"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	return p.OrderID
}
