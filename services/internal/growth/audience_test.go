package growth_test

import (
	"strings"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// withMarketingConsent publishes the sale with a marketing consent question ("news").
func withMarketingConsent(t *testing.T, r *rig) {
	t.Helper()
	if _, err := r.env.Pool.Exec(bg, `insert into control.checkout_questions (organiser_id, brand_id, id, kind, label, purpose)
		values ($1, $2, 'news', 'consent', '{"ro":"Vreau noutăți de la organizator","en":"Send me the organiser''s news"}', 'marketing')`, r.sale.Org, r.sale.Brand); err != nil {
		t.Fatal(err)
	}
	r.sale.Publish(t, func(doc map[string]any) {
		doc["rules"].(map[string]any)["checkoutQuestions"] = map[string]any{"afterContact": []any{}, "consents": []any{"news"}}
	})
}

func (r *rig) buyAs(t *testing.T, b checkout.Buyer, name, email string, news bool) *checkout.Order {
	t.Helper()
	o, _, err := r.env.Svc.CreateOrder(bg, b, r.req(item(salestest.ProductGA, 1)), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Svc.SetDetails(bg, o, checkout.Details{Name: name, Email: email, Answers: map[string]any{"news": news}}); err != nil {
		t.Fatal(err)
	}
	r.pay(t, o)
	return o
}

// Scenarios "Buyers of one organiser", "Default export" and "Buyer deleted their account": the
// consent is recorded with its wording and time; the default export holds only consenting buyers;
// every buyer only for the owner (audited); another organiser's buyers never appear; an erased
// buyer is in no table or export again.
func TestAudienceConsentExportAndErasure(t *testing.T) {
	r := newRig(t, 100, 100)
	withMarketingConsent(t, r)
	for i, c := range []bool{true, true, true, false, false} {
		r.buyAs(t, salestest.Guest(), "Fan "+string(rune('A'+i)), "fan"+string(rune('a'+i))+"@example.test", c)
	}
	// One buyer of this organiser also buys from another organiser (consenting there only).
	ana := salestest.Buyer()
	ana.Email = "ana@example.test"
	r.buyAs(t, ana, "Ana Pop", "ana@example.test", false)
	other := &rig{env: r.env, sale: r.env.NewSale(t, 10, 10), g: r.g, app: r.app}
	withMarketingConsent(t, other)
	other.buyAs(t, salestest.Buyer(), "Ana Pop", "ana@example.test", true)

	all, err := r.g.Audience(bg, r.sale.Org, growth.ScopeAll, "", 100)
	if err != nil || len(all.Buyers) != 6 {
		t.Fatalf("all %v %d", err, len(all.Buyers))
	}
	for _, b := range all.Buyers {
		if b.Email == "ana@example.test" && (b.Marketing || b.Orders != 1) {
			t.Fatalf("Ana mixes organisers: %+v", b)
		}
		if b.Marketing && (b.ConsentAt == nil || !strings.Contains(string(b.ConsentText), "noutăți")) {
			t.Fatalf("consent without its time or wording: %+v", b)
		}
	}
	page, err := r.g.ExportPage(bg, r.sale.Org, "admin-user", "admin", growth.ScopeConsenting, "", 1)
	if err != nil || len(page.Buyers) != 3 {
		t.Fatalf("default export %v %d", err, len(page.Buyers))
	}
	if _, err := r.g.ExportPage(bg, r.sale.Org, "admin-user", "admin", growth.ScopeAll, "", 1); err == nil {
		t.Fatal("an admin exported every buyer")
	}
	if p, err := r.g.ExportPage(bg, r.sale.Org, "owner-user", "owner", growth.ScopeAll, "", 1); err != nil || len(p.Buyers) != 6 {
		t.Fatalf("owner export %v", err)
	}
	ex, err := r.g.Exports(bg, r.sale.Org)
	if err != nil || len(ex) != 2 || ex[0].Scope != "all" || ex[0].Actor != "owner-user" || ex[1].Rows != 3 {
		t.Fatalf("audit %+v %v", ex, err)
	}
	theirs, _ := r.g.Audience(bg, other.sale.Org, growth.ScopeAll, "", 100)
	if len(theirs.Buyers) != 1 || !theirs.Buyers[0].Marketing {
		t.Fatalf("other organiser's audience %+v", theirs.Buyers)
	}
	// Ana erases her data (her orders were issued): she is gone from both organisers' audiences.
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set state = 'issued' where buyer_id = $1 or buyer_email = 'ana@example.test'", ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := (&tickets.Service{Pool: r.env.Pool}).Erase(bg, tickets.Person{Sub: ana.ID, Email: "ana@example.test"}); err != nil {
		t.Fatal(err)
	}
	after, _ := r.g.Audience(bg, r.sale.Org, growth.ScopeAll, "", 100)
	for _, b := range after.Buyers {
		if b.Email == "ana@example.test" {
			t.Fatal("erased buyer still listed")
		}
	}
	if len(after.Buyers) != 5 {
		t.Fatalf("after erasure %d", len(after.Buyers))
	}
	// Paging: 2 at a time covers the 5 buyers once each.
	seen, cursor := map[string]bool{}, ""
	for i := 0; i < 5; i++ {
		p, err := r.g.Audience(bg, r.sale.Org, growth.ScopeAll, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range p.Buyers {
			if seen[b.Email] {
				t.Fatalf("%s twice", b.Email)
			}
			seen[b.Email] = true
		}
		if cursor = p.Next; cursor == "" {
			break
		}
	}
	if len(seen) != 5 {
		t.Fatalf("paged %d", len(seen))
	}
}

// Review #22: a fan withdraws their marketing consent from their account; the organiser's default
// export no longer holds them, and their other buyers are unchanged.
func TestFanWithdrawsMarketingConsent(t *testing.T) {
	r := newRig(t, 100, 100)
	withMarketingConsent(t, r)
	ana := salestest.Buyer()
	ana.Email = "ana-withdraw@example.test"
	r.buyAs(t, ana, "Ana Pop", ana.Email, true)
	r.buyAs(t, salestest.Guest(), "Bo", "bo-withdraw@example.test", true)
	before, err := r.g.ExportPage(bg, r.sale.Org, "owner-user", "owner", growth.ScopeConsenting, "", 1)
	if err != nil || len(before.Buyers) != 2 {
		t.Fatalf("before %v %d", err, len(before.Buyers))
	}
	n, err := r.g.WithdrawMarketing(bg, ana.ID, ana.Email)
	if err != nil || n != 1 {
		t.Fatalf("withdraw %d %v", n, err)
	}
	after, err := r.g.ExportPage(bg, r.sale.Org, "owner-user", "owner", growth.ScopeConsenting, "", 1)
	if err != nil || len(after.Buyers) != 1 || after.Buyers[0].Email != "bo-withdraw@example.test" {
		t.Fatalf("after %v %+v", err, after.Buyers)
	}
	if n, _ := r.g.WithdrawMarketing(bg, ana.ID, ana.Email); n != 0 {
		t.Fatalf("second withdraw changed %d", n)
	}
}
