package growth_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

func promoterOf(t *testing.T, r *rig, id string) growth.Promoter {
	t.Helper()
	ps, _, err := r.g.Promoters(bg, r.sale.Org, r.sale.Event)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("promoter %s not listed", id)
	return growth.Promoter{}
}

// Scenario "Expired or unpaid orders": an order attributed to Ana that expires unpaid changes
// nothing; her paid orders count with their net; the leaderboard ranks by tickets.
func TestPromoterFiguresCountOnlyPaidOrders(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	bogdan := r.promoter(t, "Bogdan", 1000)
	anaLink, bogdanLink := r.link(t, ana), r.link(t, bogdan)
	buy := func(ref string, qty int) *checkout.Order {
		req := r.req(item(salestest.ProductGA, qty))
		req.Ref = ref
		o, err := r.hold(t, req)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	exp := buy(anaLink, 4)
	r.sale.SetHoldDeadline(t, exp.ID, time.Now().Add(-time.Minute))
	if _, err := r.env.Svc.Expire(bg, r.sale.Org, exp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Apply(bg, r.sale.Org, exp.ID); err != nil {
		t.Fatal(err)
	}
	if p := promoterOf(t, r, ana); p.Orders != 0 || p.Tickets != 0 {
		t.Fatalf("expired counted: %+v", p)
	}
	r.pay(t, buy(anaLink, 1))
	r.pay(t, buy(bogdanLink, 2))
	r.pay(t, buy(bogdanLink, 1))
	a, b := promoterOf(t, r, ana), promoterOf(t, r, bogdan)
	if a.Orders != 1 || a.Tickets != 1 || a.NetMinor != 53900 || b.Orders != 2 || b.Tickets != 3 || b.NetMinor != 3*53900 {
		t.Fatalf("ana %+v bogdan %+v", a, b)
	}
	s := r.summary(t, false)
	if len(s.Promoters) != 2 || s.Promoters[0].PromoterID != bogdan || s.Promoters[0].Tickets != 3 || s.Promoters[1].Tickets != 1 {
		t.Fatalf("leaderboard %+v", s.Promoters)
	}
}

// Scenario "Commission owed": 10% of the attributed net; marking it paid is a record; a refund after
// that leaves a negative balance (to recover), and a second mark-paid with nothing owed is refused.
func TestCommissionFollowsRefunds(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	r.code(t, growth.NewCode{Code: "ANA10", Kind: "discount", PromoterID: &ana, PercentBps: ip(1000)})
	var orders []*checkout.Order
	for i := 0; i < 2; i++ {
		req := r.req(item(salestest.ProductPlus, 1))
		req.PromoCode = "ANA10"
		o, err := r.hold(t, req)
		if err != nil {
			t.Fatal(err)
		}
		r.pay(t, o)
		orders = append(orders, o)
	}
	// Net per order: 525.52 − 53.90 = 471.62; commission 10% of 943.24 = 94.32.
	p := promoterOf(t, r, ana)
	if p.NetMinor != 2*47162 || p.CommissionMinor != 9432 || p.OwedMinor != 9432 {
		t.Fatalf("%+v", p)
	}
	if amt, err := r.g.MarkPaid(bg, r.sale.Org, r.sale.Event, ana, "RON", "owner"); err != nil || amt != 9432 {
		t.Fatalf("mark paid %d %v", amt, err)
	}
	if _, err := r.g.MarkPaid(bg, r.sale.Org, r.sale.Event, ana, "RON", "owner"); err == nil {
		t.Fatal("marked paid twice")
	}
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set state = 'refunded' where id = $1", orders[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.app.Apply(bg, r.sale.Org, orders[0].ID); err != nil {
		t.Fatal(err)
	}
	p = promoterOf(t, r, ana)
	if p.NetMinor != 47162 || p.CommissionMinor != 4716 || p.OwedMinor != 4716-9432 {
		t.Fatalf("after refund %+v", p)
	}
}

// Scenario "Revoked link": the stats link shows only that promoter; once revoked (or replaced) it
// shows nothing.
func TestStatsLinkShowsOnePromoterUntilRevoked(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	bogdan := r.promoter(t, "Bogdan", 500)
	r.code(t, growth.NewCode{Code: "ANA10", Kind: "discount", PromoterID: &ana, PercentBps: ip(1000)})
	r.code(t, growth.NewCode{Code: "BOGDAN5", Kind: "discount", PromoterID: &bogdan, PercentBps: ip(500)})
	tok, err := r.g.StatsLink(bg, r.sale.Org, r.sale.Event, ana)
	if err != nil {
		t.Fatal(err)
	}
	st, err := r.g.StatsByLink(bg, tok)
	if err != nil || st.Name != "Ana" || len(st.Codes) != 1 || st.Codes[0].Code != "ANA10" {
		t.Fatalf("stats %+v %v", st, err)
	}
	again, err := r.g.StatsLink(bg, r.sale.Org, r.sale.Event, ana)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.g.StatsByLink(bg, tok); err != growth.ErrLinkRevoked {
		t.Fatalf("replaced link still works: %v", err)
	}
	if err := r.g.RevokeStatsLink(bg, r.sale.Org, r.sale.Event, ana); err != nil {
		t.Fatal(err)
	}
	if _, err := r.g.StatsByLink(bg, again); err != growth.ErrLinkRevoked {
		t.Fatalf("revoked link still works: %v", err)
	}
	if _, err := r.g.StatsByLink(bg, "not-a-token"); err != growth.ErrLinkRevoked {
		t.Fatal("malformed token")
	}
	// Another organiser cannot make a link for this promoter.
	other := r.env.NewSale(t, 10, 10)
	if _, err := r.g.StatsLink(bg, other.Org, r.sale.Event, ana); err == nil {
		t.Fatal("cross-organiser stats link")
	}
}
