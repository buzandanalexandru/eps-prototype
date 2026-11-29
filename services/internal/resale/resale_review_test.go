package resale_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// R4 (review 5): once resale closed, a listing is not on the shop, cannot be bought, a payment of
// an order held before the close is refunded, and the worker's sweep withdraws the listing and
// makes the ticket usable again for its seller (with a "lifted" row for the door).
func TestReviewBuyAfterResaleClosed(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 20000)
	o := buy(t, r, salestest.Buyer(), l) // held while open
	r.Policy = &snapshot.ResaleRule{Enabled: true, ClosesAt: "2020-01-01T00:00:00.000Z", FeeMinor: resaletest.Fee}
	r.Publish(t)
	if _, pub, _ := r.Resale.Public(bg, r.Sale.Event); len(pub) != 0 {
		t.Fatalf("public listings after close: %d", len(pub))
	}
	if _, err := r.Resale.Buy(bg, salestest.Buyer(), resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID}); resaletest.Code(err) != resale.CodeClosed {
		t.Fatalf("buy after close: %v", err)
	}
	if out := r.Complete(t, o.ID); out.Paid || !out.Refund {
		t.Fatalf("paid after close: %+v", out)
	}
	if n, err := r.Resale.CloseSweep(bg); err != nil || n != 1 {
		t.Fatalf("close sweep: %d %v", n, err)
	}
	if st := r.Str(t, "select state || ':' || end_reason from sales.resale_listings where id = $1", l.ID); st != "closed:resale_closed" {
		t.Fatalf("listing after the sweep: %s", st)
	}
	got := r.Load(t, tk.ID)
	if got.State != "valid" || got.HolderID != seller.ID {
		t.Fatalf("ticket after the sweep: %s %s", got.State, got.HolderID)
	}
	if f := r.Feed(t, tk.ID); f[len(f)-1] != "lifted:resale_closed" {
		t.Fatalf("door feed: %v", f)
	}
}

// Review 1: a resale order is never paid by instalments: no offer, and a deposit-sized payment
// that reached completion is refunded without moving the ticket.
func TestReviewResaleNotByInstalments(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 20000)
	o := buy(t, r, salestest.Buyer(), l)
	if off, err := r.Env.Svc.Offer(bg, o); err != nil || off != nil {
		t.Fatalf("instalment offer on a resale order: %+v %v", off, err)
	}
	if out := r.CompleteWith(t, o.ID, "instalments", 1000); out.Paid || !out.Refund {
		t.Fatalf("instalment deposit completed a resale: %+v", out)
	}
	if got := r.Load(t, tk.ID); got.HolderID != seller.ID {
		t.Fatal("ticket moved on a deposit")
	}
	o2 := buy(t, r, salestest.Buyer(), l)
	if out := r.CompleteWith(t, o2.ID, "full", 100); out.Paid || !out.Refund {
		t.Fatalf("a short payment completed a resale: %+v", out)
	}
	_ = checkout.CodeNotPaidInFull
}

// Review 31: one ticket is transferred at most MaxTransfers times.
func TestReviewTransferLimit(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	holder, tk := r.Ticket(t)
	for i := 0; i < resale.MaxTransfers; i++ {
		x, err := r.Resale.CreateTransfer(bg, resaletest.Holder(holder), tk.ID, "")
		if err != nil {
			t.Fatalf("transfer %d: %v", i, err)
		}
		next := salestest.Buyer()
		if _, err := r.Resale.AcceptTransfer(bg, next, x.Token, "c1"); err != nil {
			t.Fatalf("accept %d: %v", i, err)
		}
		holder = next
	}
	if _, err := r.Resale.CreateTransfer(bg, resaletest.Holder(holder), tk.ID, ""); resaletest.Code(err) != resale.CodeXferLimit {
		t.Fatalf("a fourth transfer: %v", err)
	}
}

// Review 20: unknown links are limited for anonymous callers too (keyed by their address).
func TestReviewTransferMissesAnonymous(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	var last error
	for i := 0; i < 22; i++ {
		_, last = r.Resale.ViewTransfer(bg, "AAAAAAAAAAAAAAAAAAAAAA", "", "")
	}
	if resaletest.Code(last) != resale.CodeRateLimited {
		t.Fatalf("misses without a client key: %v", last)
	}
}

// Review 32, scenario "Sold-out product with listings": a sold-out product (nobody waiting) with
// 3 listings shows all 3 on the shop, each with its face value, cheapest first.
func TestReviewSoldOutThreeListings(t *testing.T) {
	r := resaletest.New(t, 3, 100)
	var ids []string
	for i, price := range []int64{25000, 20000, 28000} {
		seller, tk := r.Ticket(t)
		l := list(t, r, seller, tk, price)
		ids = append(ids, l.ID)
		_ = i
	}
	if r.Sale.Used(t)[salestest.PoolArena] != 3 {
		t.Fatal("GA is not sold out")
	}
	_, pub, err := r.Resale.Public(bg, r.Sale.Event)
	if err != nil || len(pub) != 3 {
		t.Fatalf("public: %+v %v", pub, err)
	}
	want := []int64{20000, 25000, 28000}
	for i, p := range pub {
		if p.PriceMinor != want[i] || p.FaceMinor != resaletest.GAAllIn || p.ProductID != salestest.ProductGA {
			t.Fatalf("listing %d: %+v", i, p)
		}
	}
	_ = ids
}
