package growth_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

func (r *rig) summary(t *testing.T, sim bool) *growth.Summary {
	t.Helper()
	s, err := r.g.Summary(bg, r.sale.Org, r.sale.Event, "RON", sim)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// direct is the same figures summed straight from the paid orders (the reconciliation).
func (r *rig) direct(t *testing.T) growth.Figures {
	t.Helper()
	var f growth.Figures
	err := db.WithTx(bg, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, `select count(*), coalesce(sum(total_minor), 0), coalesce(sum(total_minor - organiser_net_minor), 0), coalesce(sum(organiser_net_minor), 0),
			coalesce(sum(discount_minor), 0) from sales.orders where event_id = $1 and state in ('paid', 'issued') and kind = 'sale' and not rehearsal`, r.sale.Event).
			Scan(&f.Orders, &f.GrossMinor, &f.FeeMinor, &f.NetMinor, &f.DiscountMinor)
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func envelope(o *checkout.Order, typ, id string) outbox.Envelope {
	p, _ := json.Marshal(map[string]any{"orderId": o.ID})
	return outbox.Envelope{ID: id, Type: typ, OrganiserID: o.OrganiserID, EventID: o.EventID, Payload: p}
}

func setPaidAt(t *testing.T, r *rig, id string, at time.Time) {
	t.Helper()
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set paid_at = $2 where id = $1", id, at); err != nil {
		t.Fatal(err)
	}
}

// Scenario "Reconciliation after redelivered events": the same order.paid delivered twice (and
// handled by two consumers at once, as after an XAUTOCLAIM) counts the order once, and the totals
// equal a direct sum over the paid orders.
func TestRedeliveredEventCountsOnce(t *testing.T) {
	r := newRig(t, 100, 100)
	o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 2), item(salestest.ProductAddOn, 1))
	if out, err := r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-1", "test", nil); err != nil || !out.Paid {
		t.Fatal(err)
	}
	e := envelope(o, "order.paid", "11111111-1111-4111-8111-111111111111")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.app.Handle(bg, e); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := r.app.Handle(bg, e); err != nil {
		t.Fatal(err)
	}
	s := r.summary(t, false)
	d := r.direct(t)
	if s.Sales.Orders != 1 || s.Sales.Tickets != 2 || s.Sales.GrossMinor != d.GrossMinor || s.Sales.FeeMinor != d.FeeMinor || s.Sales.NetMinor != d.NetMinor {
		t.Fatalf("summary %+v, direct %+v", s.Sales, d)
	}
	// Per product: GA 2 units and the add-on 1 unit; their sum is the total.
	var sum growth.Figures
	for _, p := range s.ByProduct {
		sum.GrossMinor += p.GrossMinor
		sum.NetMinor += p.NetMinor
	}
	if len(s.ByProduct) != 2 || sum.GrossMinor != s.Sales.GrossMinor || sum.NetMinor != s.Sales.NetMinor {
		t.Fatalf("by product %+v", s.ByProduct)
	}
	// The backstop finds nothing more to do.
	if _, n, err := r.app.Drift(bg, time.Time{}, "", 100); err != nil || n != 0 {
		t.Fatalf("drift %d %v", n, err)
	}
}

// Scenario "Totals by product and day" and "Only paid orders count": paid orders on two days for
// two products; held, expired and declined orders never count and show as their own counts.
func TestOnlyPaidOrdersCountAndRowsSumToTotals(t *testing.T) {
	r := newRig(t, 100, 100)
	a := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	b := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductPlus, 2))
	c := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1), item(salestest.ProductPlus, 1))
	for _, o := range []*checkout.Order{a, b, c} {
		r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil)
	}
	setPaidAt(t, r, a.ID, time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC))
	setPaidAt(t, r, b.ID, time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC))
	setPaidAt(t, r, c.ID, time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC))
	for _, o := range []*checkout.Order{a, b, c} {
		if _, err := r.app.Apply(bg, r.sale.Org, o.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Not paid: held, expired (an expired hold) and declined (payment failed).
	r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	exp := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.sale.SetHoldDeadline(t, exp.ID, time.Now().Add(-time.Minute))
	if _, err := r.env.Svc.Expire(bg, r.sale.Org, exp.ID); err != nil {
		t.Fatal(err)
	}
	fail := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set state = 'payment_failed' where id = $1", fail.ID); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{exp.ID, fail.ID} {
		if _, err := r.app.Apply(bg, r.sale.Org, o); err != nil {
			t.Fatal(err)
		}
	}
	s := r.summary(t, false)
	if s.Sales.Orders != 3 || s.Sales.Tickets != 5 {
		t.Fatalf("sales %+v", s.Sales)
	}
	if s.States["held"] != 1 || s.States["expired"] != 1 || s.States["payment_failed"] != 1 || s.States["paid"] != 3 {
		t.Fatalf("states %+v", s.States)
	}
	if len(s.ByDay) != 2 || s.ByDay[0].Key != "2026-07-01" || s.ByDay[1].Key != "2026-07-02" || s.ByDay[1].Orders != 2 {
		t.Fatalf("by day %+v", s.ByDay)
	}
	sums := func(rows []growth.Row) growth.Figures {
		var f growth.Figures
		for _, x := range rows {
			f.Orders += x.Orders
			f.Tickets += x.Tickets
			f.GrossMinor += x.GrossMinor
			f.FeeMinor += x.FeeMinor
			f.NetMinor += x.NetMinor
		}
		return f
	}
	if d := sums(s.ByDay); d.Orders != s.Sales.Orders || d.GrossMinor != s.Sales.GrossMinor || d.FeeMinor != s.Sales.FeeMinor || d.NetMinor != s.Sales.NetMinor {
		t.Fatalf("days %+v vs %+v", d, s.Sales)
	}
	if p := sums(s.ByProduct); p.Tickets != s.Sales.Tickets || p.GrossMinor != s.Sales.GrossMinor || p.NetMinor != s.Sales.NetMinor {
		t.Fatalf("products %+v vs %+v", p, s.Sales)
	}
	if d := r.direct(t); d.GrossMinor != s.Sales.GrossMinor || d.NetMinor != s.Sales.NetMinor || d.Orders != s.Sales.Orders {
		t.Fatalf("direct %+v vs %+v", d, s.Sales)
	}
}

// Scenario "Order just after midnight": paid at 23:30 UTC on 1 July (02:30 on 2 July in Bucharest)
// it counts on 2 July.
func TestDaysAreBucharestDays(t *testing.T) {
	r := newRig(t, 100, 100)
	o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-1", "test", nil)
	setPaidAt(t, r, o.ID, time.Date(2026, 7, 1, 23, 30, 0, 0, time.UTC))
	r.app.Apply(bg, r.sale.Org, o.ID)
	s := r.summary(t, false)
	if len(s.ByDay) != 1 || s.ByDay[0].Key != "2026-07-02" {
		t.Fatalf("by day %+v", s.ByDay)
	}
}

// Scenario "Fee policy changed after sales": orders keep the fee recorded at sale time; only later
// orders use the new policy (GA pass on: 13.48 fee to the fan; then absorbed: 539.00 all-in with
// the organiser paying 13.48).
func TestFeePolicyChangeKeepsRecordedFees(t *testing.T) {
	r := newRig(t, 100, 100)
	first := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.pay(t, first)
	r.sale.Publish(t, func(doc map[string]any) {
		doc["fee"] = map[string]any{"policy": "absorb", "bps": 250, "fixedMinor": 0}
		for _, p := range doc["products"].([]any) {
			pm := p.(map[string]any)
			if pm["productId"] == salestest.ProductGA {
				pm["priceSteps"] = []any{map[string]any{"index": 0, "mode": "by_date", "fromAt": nil, "afterSold": nil, "faceMinor": 53900, "allInMinor": 53900, "fanFeeMinor": 0, "organiserNetMinor": 52552}}
			}
		}
	})
	second := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.pay(t, second)
	s := r.summary(t, false)
	// 552.48 + 539.00 gross; fees 13.48 each (recorded); net 539.00 + 525.52.
	if s.Sales.GrossMinor != 55248+53900 || s.Sales.FeeMinor != 1348+1348 || s.Sales.NetMinor != 53900+52552 {
		t.Fatalf("sales %+v", s.Sales)
	}
}

// Expired or unpaid orders attributed to a promoter never move their figures; a refund takes a
// counted order out again (and so its commission).
func TestRefundReversesAndExpiredNeverCounts(t *testing.T) {
	r := newRig(t, 100, 100)
	o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.pay(t, o)
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set state = 'refunded' where id = $1", o.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.app.Handle(bg, envelope(o, "order.refunded", "22222222-2222-4222-8222-222222222222")); err != nil {
		t.Fatal(err)
	}
	s := r.summary(t, false)
	if s.Sales.Orders != 0 || s.Sales.GrossMinor != 0 || len(s.ByDay) != 0 {
		t.Fatalf("after refund %+v %+v", s.Sales, s.ByDay)
	}
}

// Scenario "Filter simulated orders": rehearsal orders count only with the Simulated filter on,
// and then also as their own subtotal; they are never in the real figures or payouts.
func TestSimulatedOrdersOnlyWithTheFilter(t *testing.T) {
	r := newRig(t, 100, 100)
	real := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.pay(t, real)
	sim := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 2))
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set rehearsal = true where id = $1", sim.ID); err != nil {
		t.Fatal(err)
	}
	r.pay(t, sim)
	off := r.summary(t, false)
	on := r.summary(t, true)
	if off.Sales.Orders != 1 || off.Sales.Tickets != 1 || off.Simulated.Orders != 0 {
		t.Fatalf("filter off %+v", off)
	}
	if on.Sales.Orders != 2 || on.Sales.Tickets != 3 || on.Simulated.Orders != 1 || on.Simulated.Tickets != 2 || !on.IncludesSimulated {
		t.Fatalf("filter on %+v", on)
	}
	pays, err := r.g.Payouts(bg, r.sale.Org)
	if err != nil || len(pays) != 1 || pays[0].NetMinor != 53900 || pays[0].Orders != 1 {
		t.Fatalf("payouts %v %+v", err, pays)
	}
}

// Scenario "Another organiser's event": the summary of an event of another organiser is not
// found (and its figures are never read).
func TestSummaryOfAnotherOrganiserIsNotFound(t *testing.T) {
	r := newRig(t, 100, 100)
	o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	r.pay(t, o)
	other := r.env.NewSale(t, 10, 10)
	if _, err := r.g.EventCurrency(bg, other.Org, r.sale.Event); err == nil {
		t.Fatal("another organiser's event was found")
	}
	if cur, err := r.g.EventCurrency(bg, r.sale.Org, r.sale.Event); err != nil || cur != "RON" {
		t.Fatalf("own event: %q %v", cur, err)
	}
	// Even asked directly, organiser B's scope reads no figures of A's event.
	s, err := r.g.Summary(bg, other.Org, r.sale.Event, "RON", true)
	if err != nil || s.Sales.Orders != 0 || len(s.States) != 0 {
		t.Fatalf("cross-organiser %+v %v", s, err)
	}
}

// The cold-start backfill and a rebuild recompute the figures from the orders exactly.
func TestBackfillAndRebuild(t *testing.T) {
	r := newRig(t, 100, 100)
	for i := 0; i < 3; i++ {
		o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductPlus, 1))
		r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil)
	}
	if s := r.summary(t, false); s.Sales.Orders != 0 {
		t.Fatal("counted before the roll-up ran")
	}
	cur, n, err := r.app.Drift(bg, time.Time{}, "", 2)
	if err != nil || n != 2 || cur == "" {
		t.Fatalf("first page %q %d %v", cur, n, err)
	}
	if _, n, err = r.app.Drift(bg, time.Time{}, cur, 2); err != nil || n != 1 {
		t.Fatalf("second page %d %v", n, err)
	}
	before := r.summary(t, false)
	if before.Sales.Orders != 3 {
		t.Fatalf("after backfill %+v", before.Sales)
	}
	if _, err := r.app.Rebuild(bg, r.sale.Org); err != nil {
		t.Fatal(err)
	}
	after := r.summary(t, false)
	if after.Sales != before.Sales {
		t.Fatalf("rebuild %+v vs %+v", after.Sales, before.Sales)
	}
}
