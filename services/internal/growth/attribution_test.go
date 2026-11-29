package growth_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Scenario "Link then code": a fan arrives through Ana's link and types Bogdan's code: the order is
// Bogdan's (by code). The rule is decided once, at hold time, and kept on the order.
func TestAttributionCodeWinsOverLink(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	bogdan := r.promoter(t, "Bogdan", 1000)
	anaLink := r.link(t, ana)
	r.code(t, growth.NewCode{Code: "BOGDAN5", Kind: "discount", PromoterID: &bogdan, PercentBps: ip(500)})
	r.code(t, growth.NewCode{Code: "SUMMER5", Kind: "discount", PercentBps: ip(500)})

	cases := []struct {
		name, ref, code, promoter, source string
	}{
		{"link then promoter code", anaLink, "BOGDAN5", bogdan, "code"},
		{"link only", anaLink, "", ana, "link"},
		{"promoter code only", "", "bogdan5", bogdan, "code"},
		// A plain promo code has no promoter: the link's promoter keeps the order.
		{"link then plain code", anaLink, "SUMMER5", ana, "link"},
		// An unknown or malformed ref is ignored (no attribution, no error).
		{"unknown ref", "zzzzzzzzzz", "", "", ""},
		{"malformed ref", "<script>", "", "", ""},
	}
	for _, c := range cases {
		req := r.req(item(salestest.ProductGA, 1))
		req.Ref, req.PromoCode = c.ref, c.code
		o, err := r.hold(t, req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, src := "", ""
		if o.PromoterID != nil {
			got = *o.PromoterID
		}
		if o.AttrSource != nil {
			src = *o.AttrSource
		}
		if got != c.promoter || src != c.source {
			t.Fatalf("%s: promoter %q (%s), want %q (%s)", c.name, got, src, c.promoter, c.source)
		}
		// Stored on the order: a reload reads the same.
		again, err := r.env.Svc.GetIn(bg, r.sale.Org, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (again.PromoterID == nil) != (o.PromoterID == nil) || (again.PromoterID != nil && *again.PromoterID != got) {
			t.Fatalf("%s: stored attribution differs", c.name)
		}
		if _, err := r.env.Svc.Cancel(bg, again); err != nil {
			t.Fatal(err)
		}
	}
	// Another event's link is not this event's.
	other := r.env.NewSaleFor(t, r.sale.Org, r.sale.Brand, 10, 10)
	req := other.Request(item(salestest.ProductGA, 1))
	req.Ref = anaLink
	o, _, err := r.env.Svc.CreateOrder(bg, salestest.Buyer(), req, "")
	if err != nil || o.PromoterID != nil {
		t.Fatalf("other event: %v %+v", err, o)
	}
}
