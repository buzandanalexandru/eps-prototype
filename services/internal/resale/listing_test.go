package resale_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Scenario "Price above face value": a 300 RON ticket listed at 320 RON through the API is refused
// with the maximum of 300 RON; at 300 RON it is listed.
func TestPriceAboveFaceValue(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	_, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 32000)
	if resaletest.Code(err) != resale.CodePrice || resaletest.Data(err, "maxMinor") != int64(30000) {
		t.Fatalf("over face value: %v %v", err, resaletest.Data(err, "maxMinor"))
	}
	for _, p := range []int64{0, resaletest.Fee} {
		if _, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, p); resaletest.Code(err) != resale.CodePrice {
			t.Fatalf("price %d: %v", p, err)
		}
	}
	l := list(t, r, b, tk, 30000)
	if l.FaceMinor != 30000 || l.PayoutMinor != 30000-resaletest.Fee {
		t.Fatalf("listing: %+v", l)
	}
}

// Scenario "Early-bird ticket after a price rise": the maximum is what was paid, not the new price.
func TestEarlyBirdAfterPriceRise(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	r.GAPrice = 20000
	r.Publish(t)
	b, tk := r.Ticket(t)
	r.GAPrice = 35000
	r.Publish(t)
	_, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 25000)
	if resaletest.Code(err) != resale.CodePrice || resaletest.Data(err, "maxMinor") != int64(20000) {
		t.Fatalf("early bird above its price: %v %v", err, resaletest.Data(err, "maxMinor"))
	}
	if it := item(t, r, b, tk.ID); it.FaceMinor != 20000 || it.Resale == nil || it.Resale.MaxMinor != 20000 {
		t.Fatalf("item face value: %+v %+v", it.FaceMinor, it.Resale)
	}
	list(t, r, b, tk, 20000)
}

// Scenario "Ticket on an unfinished instalment plan": refused with "Finish your instalments".
func TestUnfinishedInstalments(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	r.Exec(t, "insert into sales.instalment_plans (organiser_id, order_id, state, deposit_minor, total_minor) values ($1, $2, 'active', 1000, 30000)", r.Sale.Org, tk.OrderID)
	_, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 20000)
	if resaletest.Code(err) != resale.CodeInstalments || err.Error() == "" {
		t.Fatalf("unfinished plan: %v", err)
	}
	if _, err := r.Resale.CreateTransfer(bg, resaletest.Holder(b), tk.ID, ""); resaletest.Code(err) != resale.CodeInstalments {
		t.Fatalf("transfer on an unfinished plan: %v", err)
	}
	r.Exec(t, "update sales.instalment_plans set state = 'completed' where order_id = $1", tk.OrderID)
	list(t, r, b, tk, 20000)
}

// A listed ticket is paused: no codes, the door refuses it, and it cannot be listed twice,
// transferred or upgraded; delisting before anyone buys makes it valid for the seller again
// (scenario "Delist before anyone buys").
func TestListedTicketPausedAndDelist(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	h := resaletest.Holder(b)
	list(t, r, b, tk, 25000)
	if got := r.Load(t, tk.ID); got.State != tickets.Suspended || got.Generation != tk.Generation {
		t.Fatalf("listed ticket: %+v", got)
	}
	if _, err := r.Tickets.CodesFor(bg, h, tk.ID); resaletest.Code(err) != tickets.CodeListed {
		t.Fatalf("codes of a listed ticket: %v", err)
	}
	if _, err := r.Resale.List(bg, h, tk.ID, 25000); resaletest.Code(err) != resale.CodeBlocked || resaletest.Data(err, "reason") != "listed" {
		t.Fatalf("listed twice: %v", err)
	}
	if _, err := r.Resale.CreateTransfer(bg, h, tk.ID, ""); resaletest.Code(err) != resale.CodeBlocked {
		t.Fatalf("transfer of a listed ticket: %v", err)
	}
	if _, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en"); resaletest.Code(err) == "" {
		t.Fatal("upgrade of a listed ticket allowed")
	}
	d, st, dev := doorRig(t, r)
	if res := scan(t, d, st, r.Sale.Event, dev, tk, time.Now()); res.Result != "rejected" || res.Reason != "listed" {
		t.Fatalf("door scan of a listed ticket: %+v", res)
	}
	if err := r.Resale.Delist(bg, h, tk.ID); err != nil {
		t.Fatalf("delist: %v", err)
	}
	if got := r.Load(t, tk.ID); got.State != tickets.Valid || got.Generation != tk.Generation {
		t.Fatalf("delisted ticket: %+v", got)
	}
	if _, err := r.Tickets.CodesFor(bg, h, tk.ID); err != nil {
		t.Fatalf("codes after delisting: %v", err)
	}
	if f := r.Feed(t, tk.ID); f[1] != "suspended:listed" || f[len(f)-1] != "lifted:delisted" {
		t.Fatalf("door feed: %v", f)
	}
	if n := r.Int(t, "select count(*) from sales.resale_listings where ticket_id = $1 and state = 'withdrawn'", tk.ID); n != 1 {
		t.Fatalf("withdrawn listings: %d", n)
	}
}

// Scenario "Delist while a buyer holds it": refused until the hold ends.
func TestDelistWhileBuyerHolds(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	l := list(t, r, b, tk, 25000)
	o := buy(t, r, salestest.Buyer(), l)
	if err := r.Resale.Delist(bg, resaletest.Holder(b), tk.ID); resaletest.Code(err) != resale.CodeHeld {
		t.Fatalf("delist under a hold: %v", err)
	}
	// The hold ends (the buyer cancels): the seller may delist.
	if _, err := r.Env.Svc.Cancel(bg, o); err != nil {
		t.Fatal(err)
	}
	if err := r.Resale.Delist(bg, resaletest.Holder(b), tk.ID); err != nil {
		t.Fatalf("delist after the hold ended: %v", err)
	}
}

// Scenario "Ticket already scanned at the door": an entry scanned before the ticket was listed (an
// offline door) closes the listing, which is no longer offered, and counts as the entry; a buyer
// already holding it is refunded at payment.
func TestEntryClosesListing(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	before := time.Now().Add(-10 * time.Minute)
	l := list(t, r, b, tk, 25000)
	o := buy(t, r, salestest.Buyer(), l)
	d, st, dev := doorRig(t, r)
	if res := scan(t, d, st, r.Sale.Event, dev, tk, before); res.Result != "admitted" {
		t.Fatalf("entry from before the listing: %+v", res)
	}
	if s := r.Str(t, "select state || ':' || coalesce(end_reason, '') from sales.resale_listings where id = $1", l.ID); s != "closed:admitted" {
		t.Fatalf("listing after the entry: %s", s)
	}
	if got := r.Load(t, tk.ID); got.State != tickets.Valid {
		t.Fatalf("ticket after the entry: %+v", got)
	}
	_, list2, err := r.Resale.Public(bg, r.Sale.Event)
	if err != nil || len(list2) != 0 {
		t.Fatalf("still offered: %v %v", list2, err)
	}
	if out := r.Complete(t, o.ID); !out.Refund || r.Load(t, tk.ID).HolderID != b.ID {
		t.Fatalf("payment for a closed listing: %+v", out)
	}
	// And a ticket already admitted cannot be listed.
	if _, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 25000); resaletest.Code(err) != resale.CodeBlocked || resaletest.Data(err, "reason") != "admitted" {
		t.Fatalf("list an admitted ticket: %v", err)
	}
}

// Only the holder can list, and only an account (a guest is asked to sign in).
func TestOnlyTheHolderLists(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	_, tk := r.Ticket(t)
	if _, err := r.Resale.List(bg, resaletest.Holder(salestest.Buyer()), tk.ID, 20000); resaletest.Code(err) != tickets.CodeNotFound {
		t.Fatalf("someone else lists: %v", err)
	}
	g := salestest.Guest()
	if _, err := r.Resale.List(bg, resaletest.Holder(g), tk.ID, 20000); resaletest.Code(err) != resale.CodeSignIn {
		t.Fatalf("guest lists: %v", err)
	}
	var _ = checkout.KindResale
}
