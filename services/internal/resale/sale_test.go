package resale_test

import (
	"sync"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Scenario "Resale sale completes": the buyer pays at the provider; the ticket has a new
// generation held by the buyer with its name cleared (the buyer is asked to name it on a named
// product), the seller's wallet and ticket page show it as sold, and the revocation feed lists the
// old generation.
func TestResaleSaleCompletes(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	r.Exec(t, "update sales.tickets set holder_name = 'Ana Pop' where id = $1", tk.ID)
	l := list(t, r, seller, tk, 28000)
	buyer := salestest.Buyer()
	o := buy(t, r, buyer, l)
	if o.Kind != checkout.KindResale || o.TotalMinor != 28000 || len(o.Lines) != 1 || o.Lines[0].UnitAllInMinor != 28000 {
		t.Fatalf("resale order: %+v", o)
	}
	o = r.Sale.Details(t, o)
	press(t, r, buyer, o, "approve")
	waitState(t, r, o.ID, checkout.Issued)
	got := r.Load(t, tk.ID)
	if got.HolderID != buyer.ID || got.Generation != tk.Generation+1 || got.HolderName != nil || got.State != tickets.Valid {
		t.Fatalf("reissued ticket: %+v", got)
	}
	f := r.Feed(t, tk.ID)
	if f[len(f)-2] != "revoked:resold" || f[len(f)-1] != "lifted:resold" {
		t.Fatalf("door feed: %v", f)
	}
	if n := r.Int(t, "select generation from sales.door_feed where ticket_id = $1 and kind = 'revoked' order by seq desc limit 1", tk.ID); n != int64(tk.Generation+1) {
		t.Fatalf("revocation below generation %d", n)
	}
	// The seller: the ticket moved (sold), the trip shows the sale with the payout.
	if _, err := r.Tickets.TicketFor(bg, resaletest.Holder(seller), tk.ID); resaletest.Code(err) != tickets.CodeMoved || resaletest.Data(err, "reason") != "resold" {
		t.Fatalf("seller's ticket page: %v", err)
	}
	if _, err := r.Tickets.CodesFor(bg, resaletest.Holder(seller), tk.ID); resaletest.Code(err) != tickets.CodeMoved {
		t.Fatalf("seller's codes: %v", err)
	}
	trip, err := r.Tickets.TripOf(bg, resaletest.Holder(seller))
	if err != nil || len(trip.Moved) != 1 || trip.Moved[0].Reason != "sold" || *trip.Moved[0].PayoutMinor != 28000-resaletest.Fee {
		t.Fatalf("seller's trip: %+v %v", trip, err)
	}
	// The buyer holds it and gets codes for the new generation.
	codes, err := r.Tickets.CodesFor(bg, resaletest.Holder(buyer), tk.ID)
	if err != nil || codes.Generation != tk.Generation+1 {
		t.Fatalf("buyer's codes: %+v %v", codes, err)
	}
	if s := r.Str(t, "select state from sales.resale_listings where id = $1", l.ID); s != "sold" {
		t.Fatalf("listing: %s", s)
	}
}

// Scenario "Payment for a resale ticket fails": a declined payment keeps the hold (the buyer may
// retry); when the hold expires the listing returns to listed and the ticket stays with the
// seller unchanged.
func TestResalePaymentFails(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	buyer := salestest.Buyer()
	o := r.Sale.Details(t, buy(t, r, buyer, l))
	press(t, r, buyer, o, "decline_funds")
	waitState(t, r, o.ID, checkout.PaymentFailed)
	if _, pub, _ := r.Resale.Public(bg, r.Sale.Event); len(pub) != 0 {
		t.Fatalf("held listing offered: %v", pub)
	}
	r.Sale.SetHoldDeadline(t, o.ID, time.Now().Add(-time.Second))
	if n, err := r.Env.Svc.ExpireBatch(bg, r.Sale.Org, []string{o.ID}); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	_, pub, err := r.Resale.Public(bg, r.Sale.Event)
	if err != nil || len(pub) != 1 || pub[0].ID != l.ID || pub[0].FaceMinor != 30000 || pub[0].PriceMinor != 28000 {
		t.Fatalf("listing after the hold: %+v %v", pub, err)
	}
	if got := r.Load(t, tk.ID); got.HolderID != seller.ID || got.Generation != tk.Generation || got.State != tickets.Suspended {
		t.Fatalf("seller's ticket changed: %+v", got)
	}
	// Someone else can now buy it.
	buy(t, r, salestest.Buyer(), l)
}

// Scenario "Two buyers pick the same listing": one gets the hold, the other is told it is no
// longer available.
func TestTwoBuyersSameListing(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = r.Resale.Buy(bg, salestest.Buyer(), resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID})
		}(i)
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case resaletest.Code(err) != resale.CodeGone:
			t.Fatalf("loser's answer: %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d buyers got the hold", won)
	}
	if n := r.Int(t, "select count(*) from sales.orders where listing_id = $1 and state = 'held'", l.ID); n != 1 {
		t.Fatalf("live resale orders: %d", n)
	}
}

// The seller cannot buy their own listing, and a late payment after another buyer took the
// listing is refunded without moving the ticket.
func TestOwnListingAndLatePayment(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	if _, err := r.Resale.Buy(bg, seller, resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID}); resaletest.Code(err) != resale.CodeOwn {
		t.Fatalf("own listing: %v", err)
	}
	first := buy(t, r, salestest.Buyer(), l)
	if _, err := r.Env.Svc.Cancel(bg, first); err != nil {
		t.Fatal(err)
	}
	second := buy(t, r, salestest.Buyer(), l)
	if out := r.Complete(t, first.ID); !out.Refund {
		t.Fatalf("late payment of the first buyer: %+v", out)
	}
	if got := r.Load(t, tk.ID); got.HolderID != seller.ID {
		t.Fatalf("ticket moved on a refunded payment: %+v", got)
	}
	if out := r.Complete(t, second.ID); !out.Paid {
		t.Fatalf("second buyer: %+v", out)
	}
	if r.Load(t, tk.ID).HolderID == seller.ID {
		t.Fatal("ticket not moved to the second buyer")
	}
}

// A buyer at their cap per person cannot hold a resale ticket (caps count resale buys).
func TestResaleCountsAgainstTheCap(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	// The buyer already bought 2 tickets for the event.
	buyer := salestest.Buyer()
	r.Paid(t, buyer, checkout.Item{ProductID: salestest.ProductGA, Qty: 2})
	// A sale moment with a waiting room and a cap of 2 per person: a resale buy needs no pass, but
	// its cap applies.
	st := r.Env.Open()
	st.CapPerPerson, st.CapPerOrder = 2, 2
	r.Env.NewSale(t, r.Sale, st)
	if _, err := r.Resale.Buy(bg, buyer, resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID}); resaletest.Code(err) != "EPS-CAP-REACHED" {
		t.Fatalf("buyer at the cap: %v", err)
	}
	// Someone with room under the cap holds it without a pass, and the order records the cap.
	o := buy(t, r, salestest.Buyer(), l)
	if o.SaleID != nil {
		t.Fatalf("resale order took a sale's pass: %+v", o.SaleID)
	}
	if n := r.Int(t, "select cap_per_person from sales.orders where id = $1", o.ID); n != 2 {
		t.Fatalf("order's cap: %d", n)
	}
}
