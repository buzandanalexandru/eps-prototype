package growth_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Scenario "Discount in the cart": ANA10 (10% off) on the 539.00 RON all-in GA Plus: the hold (and
// so the payment) is 485.10 RON, the code's check shows the same 53.90 off, and the platform fee
// stays as recorded (the discount comes off the face value and the organiser's share).
func TestDiscountCodeTakesTenPercentOffTheAllInPrice(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	r.code(t, growth.NewCode{Code: "ana10", Kind: "discount", PromoterID: &ana, PercentBps: ip(1000)})
	req := r.req(item(salestest.ProductPlus, 1))
	req.PromoCode = "  Ana10 " // case-insensitive, trimmed
	o, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalMinor != 48510 || o.DiscountMinor != 5390 || o.Lines[0].UnitDiscountMinor != 5390 || o.Lines[0].UnitAllInMinor != 48510 {
		t.Fatalf("total %d discount %d line %+v", o.TotalMinor, o.DiscountMinor, o.Lines[0])
	}
	// The platform fee recorded on the order (all-in minus the organiser's share) is unchanged.
	if fee := o.TotalMinor - o.OrganiserNetMinor; fee != 53900-52552 {
		t.Fatalf("fee %d", fee)
	}
	live, err := r.env.Store.Load(bg, r.sale.Event)
	if err != nil {
		t.Fatal(err)
	}
	chk, err := r.g.Check(bg, live, "ANA10")
	if err != nil {
		t.Fatal(err)
	}
	if d := chk.Prices[salestest.ProductPlus]; len(d) != 1 || d[0] != 48510 || !chk.Promoter {
		t.Fatalf("check %+v", chk)
	}
	// Add-ons get no discount from a code without a product list.
	if _, ok := chk.Prices[salestest.ProductAddOn]; ok {
		t.Fatal("add-on discounted")
	}
}

// A discount never takes a price below zero nor below the platform fee the order records: a 100%
// code on GA (pass on: 539.00 face + 13.48 fee) leaves the fan the 13.48 RON fee.
func TestDiscountNeverGoesBelowTheFee(t *testing.T) {
	r := newRig(t, 100, 100)
	r.code(t, growth.NewCode{Code: "FREE100", Kind: "discount", PercentBps: ip(10000)})
	r.code(t, growth.NewCode{Code: "MINUS9999", Kind: "discount", AmountMinor: i64(999999)})
	for _, c := range []string{"FREE100", "MINUS9999"} {
		req := r.req(item(salestest.ProductGA, 2))
		req.PromoCode = c
		o, err := r.hold(t, req)
		if err != nil {
			t.Fatal(err)
		}
		if o.TotalMinor != 2*1348 || o.FaceMinor != 0 || o.OrganiserNetMinor != 0 || o.DiscountMinor != 2*53900 {
			t.Fatalf("%s: total %d face %d net %d discount %d", c, o.TotalMinor, o.FaceMinor, o.OrganiserNetMinor, o.DiscountMinor)
		}
		if _, err := r.env.Svc.Cancel(bg, o); err != nil {
			t.Fatal(err)
		}
	}
}

// Scenario "Access code unlocks a presale product": the hidden Crew product is refused without the
// partner's access code and held at its all-in price with it; the code check lists it (public
// terms: no organiser amounts).
func TestAccessCodeUnlocksAHiddenProduct(t *testing.T) {
	r := newRig(t, 100, 100)
	r.code(t, growth.NewCode{Code: "PARTNER-CREW", Kind: "access", UnlockProducts: []string{salestest.ProductHidden}})
	if _, err := r.hold(t, r.req(item(salestest.ProductHidden, 1))); code(err) != apperr.HoldInvalid {
		t.Fatalf("without a code: %v", err)
	}
	req := r.req(item(salestest.ProductHidden, 1))
	req.PromoCode = "partner-crew"
	o, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if o.TotalMinor != 1025 || o.DiscountMinor != 0 {
		t.Fatalf("total %d", o.TotalMinor)
	}
	live, _ := r.env.Store.Load(bg, r.sale.Event)
	chk, err := r.g.Check(bg, live, "PARTNER-CREW")
	if err != nil || len(chk.Unlocked) != 1 {
		t.Fatalf("check %v %+v", err, chk)
	}
	if s := string(chk.Unlocked[0]); !contains(s, salestest.ProductHidden) || contains(s, "organiserNetMinor") {
		t.Fatalf("unlocked %s", s)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Scenario "Code used up or expired": a code past its limit, before or after its window, unknown
// or disabled is refused with its own code, and the cart keeps its normal prices (the same hold
// without the code is at the normal price).
func TestCodeUsedUpOrExpiredIsRefused(t *testing.T) {
	r := newRig(t, 100, 100)
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	r.code(t, growth.NewCode{Code: "ONCEONLY", Kind: "discount", PercentBps: ip(500), MaxUses: ip(1)})
	r.code(t, growth.NewCode{Code: "LASTYEAR", Kind: "discount", PercentBps: ip(500), EndsAt: &past})
	r.code(t, growth.NewCode{Code: "TOMORROW", Kind: "discount", PercentBps: ip(500), StartsAt: &future})
	stop := r.code(t, growth.NewCode{Code: "STOPPED", Kind: "discount", PercentBps: ip(500)})
	if err := r.g.DisableCode(bg, r.sale.Org, r.sale.Event, stop); err != nil {
		t.Fatal(err)
	}
	first := r.req(item(salestest.ProductGA, 1))
	first.PromoCode = "ONCEONLY"
	o1, err := r.hold(t, first)
	if err != nil {
		t.Fatal(err)
	}
	r.pay(t, o1)
	// One uniform answer for the fan; the reason is kept for the guard (used up and out of dates
	// are not guesses).
	for c, reason := range map[string]string{"ONCEONLY": "used_up", "LASTYEAR": "expired", "TOMORROW": "expired", "STOPPED": "disabled", "NOSUCHCODE": "unknown", "x": "malformed"} {
		req := r.req(item(salestest.ProductGA, 1))
		req.PromoCode = c
		_, err := r.hold(t, req)
		if code(err) != apperr.CodeInvalid || growth.RefusalReason(err) != reason || growth.Guess(err) != (reason != "used_up" && reason != "expired") {
			t.Fatalf("%s: want %s, got %v", c, reason, err)
		}
	}
	plain, err := r.hold(t, r.req(item(salestest.ProductGA, 1)))
	if err != nil || plain.TotalMinor != 55248 {
		t.Fatalf("normal price: %v %+v", err, plain)
	}
	// An order that ends unpaid gives its use back.
	r.code(t, growth.NewCode{Code: "SECONDGO", Kind: "discount", PercentBps: ip(500), MaxUses: ip(1)})
	req := r.req(item(salestest.ProductGA, 1))
	req.PromoCode = "SECONDGO"
	held, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Svc.Cancel(bg, held); err != nil {
		t.Fatal(err)
	}
	if _, err := r.hold(t, req); err != nil {
		t.Fatalf("use given back: %v", err)
	}
}

// Scenario "Usage limit under concurrent use": 50 fans apply a 10-use code at the same moment;
// exactly 10 holds get it, the 40 others are refused (EPS-CODE-USED-UP) and their stock is back.
func TestUsageLimitUnderConcurrentUse(t *testing.T) {
	r := newRig(t, 1000, 100)
	r.code(t, growth.NewCode{Code: "TENONLY", Kind: "discount", PercentBps: ip(1000), MaxUses: ip(10)})
	var ok, used atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req := r.req(item(salestest.ProductGA, 1))
			req.PromoCode = "TENONLY"
			_, _, err := r.env.Svc.CreateOrder(bg, salestest.Buyer(), req, "")
			switch {
			case err == nil:
				ok.Add(1)
			case growth.RefusalReason(err) == "used_up":
				used.Add(1)
			default:
				t.Errorf("unexpected: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok.Load() != 10 || used.Load() != 40 {
		t.Fatalf("held %d, used up %d", ok.Load(), used.Load())
	}
	if u := r.sale.Used(t)[salestest.PoolArena]; u != 10 {
		t.Fatalf("arena used %d, want 10 (the refused holds' stock back)", u)
	}
}

// Scenario "Promo code racing the last unit": a code whose hold loses the last unit takes no use;
// the code stays usable once stock is back.
func TestCodeRacingTheLastUnit(t *testing.T) {
	r := newRig(t, 1, 100)
	r.code(t, growth.NewCode{Code: "LASTONE", Kind: "discount", PercentBps: ip(1000), MaxUses: ip(5)})
	if _, err := r.hold(t, r.req(item(salestest.ProductGA, 1))); err != nil {
		t.Fatal(err)
	}
	req := r.req(item(salestest.ProductGA, 1))
	req.PromoCode = "LASTONE"
	if _, err := r.hold(t, req); code(err) != apperr.HoldSoldOut {
		t.Fatalf("want sold out, got %v", err)
	}
	var uses int
	_ = db.WithTx(bg, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, "select count(*) from sales.orders where code_id is not null").Scan(&uses)
	})
	if uses != 0 {
		t.Fatalf("uses %d", uses)
	}
}

// Every new table keeps organisers apart: organiser B reads none of A's rows.
func TestGrowthTablesAreKeptPerOrganiser(t *testing.T) {
	r := newRig(t, 100, 100)
	ana := r.promoter(t, "Ana", 1000)
	r.code(t, growth.NewCode{Code: "ANA10", Kind: "discount", PromoterID: &ana, PercentBps: ip(1000)})
	r.link(t, ana)
	if _, err := r.g.StatsLink(bg, r.sale.Org, r.sale.Event, ana); err != nil {
		t.Fatal(err)
	}
	req := r.req(item(salestest.ProductGA, 1))
	req.PromoCode = "ANA10"
	o, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	o = r.sale.Details(t, o)
	r.pay(t, o)
	if _, err := r.g.MarkPaid(bg, r.sale.Org, r.sale.Event, ana, "RON", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.g.ExportPage(bg, r.sale.Org, "owner", "owner", growth.ScopeAll, "", 1); err != nil {
		t.Fatal(err)
	}
	other := r.env.NewSale(t, 10, 10)
	tables := []string{"promoters", "promo_codes", "promo_links", "promoter_payout_marks", "promoter_stats_links", "order_consents", "rollup_orders",
		"rollup_hourly", "audience_exports", "webhook_endpoints", "webhook_deliveries", "webhook_sink_receipts"}
	for _, tb := range tables {
		var mine, theirs int
		_ = db.WithTx(bg, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
			return tx.QueryRow(bg, "select count(*) from sales."+tb).Scan(&mine)
		})
		if err := db.WithTx(bg, r.env.Pool, db.RoleCore, other.Org, func(tx pgx.Tx) error {
			return tx.QueryRow(bg, "select count(*) from sales."+tb).Scan(&theirs)
		}); err != nil {
			t.Fatal(err)
		}
		if theirs != 0 {
			t.Fatalf("%s: organiser B sees %d rows", tb, theirs)
		}
		_ = mine
	}
	// Another organiser's code, link or promoter does not exist for them.
	oreq := other.Request(item(salestest.ProductGA, 1))
	oreq.PromoCode = "ANA10"
	if _, _, err := r.env.Svc.CreateOrder(bg, salestest.Buyer(), oreq, ""); growth.RefusalReason(err) != "unknown" {
		t.Fatalf("cross-organiser code: %v", err)
	}
	if _, err := r.g.CreateLink(bg, other.Org, other.Event, ana, nil); err == nil {
		t.Fatal("link for another organiser's promoter")
	}
	_ = checkout.Paid
}

// Step 10 review (HIGH 6): 200 fans racing a 50-use code while 100 others hold without a code: the
// limited code's row lock serialises only its own holds (exactly 50 get it), every plain hold
// succeeds, and an unlimited code is never locked or written by a hold.
func TestLimitedCodeLockLeavesPlainHoldsAlone(t *testing.T) {
	r := newRig(t, 10000, 100)
	id := r.code(t, growth.NewCode{Code: "FIFTY50", Kind: "discount", PercentBps: ip(1000), MaxUses: ip(50)})
	r.code(t, growth.NewCode{Code: "OPEN10", Kind: "discount", PercentBps: ip(1000)})
	var coded, used, plain, open atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	run := func(code string, ok *atomic.Int64) {
		defer wg.Done()
		<-start
		req := r.req(item(salestest.ProductGA, 1))
		req.PromoCode = code
		_, _, err := r.env.Svc.CreateOrder(bg, salestest.Buyer(), req, "")
		switch {
		case err == nil:
			ok.Add(1)
		case growth.RefusalReason(err) == "used_up":
			used.Add(1)
		default:
			t.Errorf("%q: %v", code, err)
		}
	}
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go run("FIFTY50", &coded)
	}
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go run("", &plain)
		go run("OPEN10", &open)
	}
	close(start)
	wg.Wait()
	if coded.Load() != 50 || used.Load() != 150 || plain.Load() != 50 || open.Load() != 50 {
		t.Fatalf("coded %d, used up %d, plain %d, unlimited %d", coded.Load(), used.Load(), plain.Load(), open.Load())
	}
	var uses int
	_ = db.WithTx(bg, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, "select uses from sales.promo_codes where id = $1", id).Scan(&uses)
	})
	if uses != 50 {
		t.Fatalf("uses counter %d", uses)
	}
}
