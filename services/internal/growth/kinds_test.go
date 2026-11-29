package growth_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Scenario "Order kinds" (organiser-dashboard): after two GA sales, an upgrade of one ticket (GA to
// GA Plus: 250 RON difference + 20 RON fee) and a face-value resale of the other (280 RON, 15 RON
// resale fee), Sales still holds the two new tickets only; the upgrade is its own line (270 RON,
// no ticket) and so is the resale (280 RON volume, 15 RON the organiser's net, no ticket); a
// refund then takes its order out of every figure.
func TestUpgradeAndResaleAreTheirOwnLines(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	g := &growth.Service{Pool: r.Env.Pool}
	app := &growth.Applier{Svc: g, Snaps: r.Env.Store}
	b1, tk1 := r.Ticket(t)
	b2, tk2 := r.Ticket(t)
	up, err := r.Upgrade.Start(bg, b1, tk1.ID, salestest.ProductPlus, "en")
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Complete(t, up.ID); !out.Paid {
		t.Fatalf("upgrade: %+v", out)
	}
	l, err := r.Resale.List(bg, resaletest.Holder(b2), tk2.ID, 28000)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := r.Resale.Buy(bg, salestest.Buyer(), resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID, Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Complete(t, ro.ID); !out.Paid {
		t.Fatalf("resale: %+v", out)
	}
	for cursor := ""; ; {
		next, _, err := app.Drift(bg, time.Time{}, cursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	s, err := g.Summary(bg, r.Sale.Org, r.Sale.Event, "RON", false)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sales.Orders != 2 || s.Sales.Tickets != 2 || s.Sales.GrossMinor != 2*resaletest.GAAllIn {
		t.Fatalf("sales %+v", s.Sales)
	}
	if s.Upgrades.Orders != 1 || s.Upgrades.Tickets != 0 || s.Upgrades.GrossMinor != 27000 || s.Upgrades.NetMinor != 27000 {
		t.Fatalf("upgrades %+v", s.Upgrades)
	}
	if s.Resale.Orders != 1 || s.Resale.Tickets != 0 || s.Resale.GrossMinor != 28000 || s.Resale.FeeMinor != 0 || s.Resale.NetMinor != resaletest.Fee {
		t.Fatalf("resale %+v", s.Resale)
	}
	// The per-product table holds new-ticket sales only (no upgrade or resale rows).
	var units int64
	for _, p := range s.ByProduct {
		units += p.Tickets
	}
	if units != 2 {
		t.Fatalf("by product %+v", s.ByProduct)
	}
	pays, err := g.Payouts(bg, r.Sale.Org)
	if err != nil || len(pays) != 1 || pays[0].NetMinor != s.Sales.NetMinor+27000+resaletest.Fee {
		t.Fatalf("payouts %+v %v (sales net %d)", pays, err, s.Sales.NetMinor)
	}
	r.Exec(t, "update sales.orders set state = 'refunded' where id = $1", up.ID)
	if _, err := app.Apply(bg, r.Sale.Org, up.ID); err != nil {
		t.Fatal(err)
	}
	s, _ = g.Summary(bg, r.Sale.Org, r.Sale.Event, "RON", false)
	if s.Upgrades.Orders != 0 || s.Upgrades.GrossMinor != 0 {
		t.Fatalf("after the upgrade's refund %+v", s.Upgrades)
	}
	_ = checkout.Paid
}
