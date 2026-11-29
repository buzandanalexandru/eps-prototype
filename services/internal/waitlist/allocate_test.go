package waitlist_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Scenario "A resale listing fills the waitlist": with 3 fans waiting, a new listing is held for
// the first: they are charged the listing price, the ticket is reissued to them, the seller is
// paid out, and the listing never appears on the storefront.
func TestListingFillsWaitlist(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	fans := []string{}
	first := salestest.Buyer()
	e1 := join(t, r, first, "approve")
	for i := 0; i < 2; i++ {
		join(t, r, salestest.Buyer(), "approve")
	}
	_ = fans
	l, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000)
	if err != nil {
		t.Fatal(err)
	}
	if _, pub, _ := r.Resale.Public(bg, r.Sale.Event); len(pub) != 0 {
		t.Fatalf("waitlist listing on the shop: %v", pub)
	}
	// Nobody else can buy it meanwhile.
	if _, err := r.Resale.Buy(bg, salestest.Buyer(), resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID}); resaletest.Code(err) != resale.CodeGone {
		t.Fatalf("direct buy of a waitlist listing: %v", err)
	}
	n, err := r.Waitlist.Tick(bg)
	if err != nil || n != 1 {
		t.Fatalf("tick: %d %v", n, err)
	}
	if got := r.Load(t, ticketID); got.HolderID != first.ID {
		t.Fatalf("ticket went to %s", got.HolderID)
	}
	if st, captured := authStatus(t, r, e1.ID); st != "captured" || captured != 28000 {
		t.Fatalf("first fan's capture: %s %d", st, captured)
	}
	if e := mine(t, r, first); e.State != "allocated" || e.TicketID == nil || *e.TicketID != ticketID {
		t.Fatalf("first fan's place: %+v", e)
	}
	if bal := r.Int(t, "select balance_minor from sales.wallet_accounts where kind = 'fan_balance' and owner = $1", seller.ID); bal != 28000-resaletest.Fee {
		t.Fatalf("seller's payout: %d", bal)
	}
	if s := r.Str(t, "select state from sales.resale_listings where id = $1", l.ID); s != "sold" {
		t.Fatalf("listing: %s", s)
	}
	if n := r.Int(t, "select count(*) from sales.waitlist_entries where state = 'waiting'"); n != 2 {
		t.Fatalf("still waiting: %d", n)
	}
}

// Scenario "Capture fails for the first person": that fan is removed with a notice and the second
// fan gets the ticket.
func TestCaptureFailsForFirst(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	first, second := salestest.Buyer(), salestest.Buyer()
	e1 := join(t, r, first, "capture_fails")
	join(t, r, second, "approve")
	if _, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Waitlist.Tick(bg); err != nil || n != 1 {
		t.Fatalf("tick: %d %v", n, err)
	}
	if e := mine(t, r, first); e.State != "failed" || e.Reason == nil || *e.Reason != "capture_failed" {
		t.Fatalf("first fan: %+v", e)
	}
	if st, _ := authStatus(t, r, e1.ID); st == "captured" {
		t.Fatal("first fan charged")
	}
	if got := r.Load(t, ticketID); got.HolderID != second.ID {
		t.Fatalf("ticket went to %s", got.HolderID)
	}
	if n := r.Int(t, "select count(*) from sales.orders where kind = 'resale' and state = 'cancelled'"); n != 1 {
		t.Fatalf("the failed fan's order: %d cancelled", n)
	}
}

// Nobody waiting can pay the price (or nobody waits): the listing goes on the shop.
func TestListingReleasedToShop(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	b := salestest.Buyer()
	e := join(t, r, b, "approve")
	// The fan's window ends: the place expires (voided) and the listing goes on the shop.
	r.Exec(t, "update sales.waitlist_entries set window_ends_at = now() - interval '1 second' where id = $1", e.ID)
	if _, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Waitlist.Tick(bg); err != nil {
		t.Fatal(err)
	}
	if got := mine(t, r, b); got.State != "expired" {
		t.Fatalf("expired place: %+v", got)
	}
	if st, _ := authStatus(t, r, e.ID); st != "voided" {
		t.Fatalf("authorisation after the window: %s", st)
	}
	_, pub, _ := r.Resale.Public(bg, r.Sale.Event)
	if len(pub) != 1 {
		t.Fatalf("listing not on the shop: %v", pub)
	}
	if got := r.Load(t, ticketID); got.HolderID != seller.ID {
		t.Fatalf("ticket moved without a buyer: %+v", got)
	}
	_ = time.Second
}
