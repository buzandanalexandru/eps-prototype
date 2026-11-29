package resale_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Scenario "Friend accepts": the friend opens the link signed in and accepts; the ticket is
// reissued to them, leaves the sender's wallet and the sender's old code is revoked. The link
// shows the event and product only.
func TestFriendAccepts(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	sender, tk := r.Ticket(t)
	r.Exec(t, "update sales.tickets set holder_name = 'Ana Pop' where id = $1", tk.ID)
	x, err := r.Resale.CreateTransfer(bg, resaletest.Holder(sender), tk.ID, "")
	if err != nil || len(x.Token) != 22 {
		t.Fatalf("transfer: %+v %v", x, err)
	}
	v, err := r.Resale.ViewTransfer(bg, x.Token, "c1", "")
	if err != nil || v.State != "pending" || v.ProductName.EN == "" || v.TicketID != nil {
		t.Fatalf("view: %+v %v", v, err)
	}
	friend := salestest.Buyer()
	if _, err := r.Resale.AcceptTransfer(bg, salestest.Guest(), x.Token, "c1"); resaletest.Code(err) != resale.CodeSignIn {
		t.Fatalf("guest accepts: %v", err)
	}
	v, err = r.Resale.AcceptTransfer(bg, friend, x.Token, "c1")
	if err != nil || v.State != "accepted" || v.TicketID == nil || *v.TicketID != tk.ID {
		t.Fatalf("accept: %+v %v", v, err)
	}
	got := r.Load(t, tk.ID)
	if got.HolderID != friend.ID || got.Generation != tk.Generation+1 || got.HolderName != nil {
		t.Fatalf("ticket after accept: %+v", got)
	}
	if f := r.Feed(t, tk.ID); f[len(f)-1] != "revoked:transferred" {
		t.Fatalf("feed: %v", f)
	}
	if _, err := r.Tickets.CodesFor(bg, resaletest.Holder(sender), tk.ID); resaletest.Code(err) != tickets.CodeMoved {
		t.Fatalf("sender's codes: %v", err)
	}
	trip, _ := r.Tickets.TripOf(bg, resaletest.Holder(sender))
	for _, e := range trip.Events {
		if len(e.Items) > 0 {
			t.Fatalf("ticket still in the sender's wallet: %+v", e.Items)
		}
	}
	if len(trip.Moved) != 1 || trip.Moved[0].Reason != "transferred" {
		t.Fatalf("sender's moved tickets: %+v", trip.Moved)
	}
}

// Scenario "Sender cancels": the link stops working and the ticket stays with the sender.
func TestSenderCancels(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	sender, tk := r.Ticket(t)
	x, err := r.Resale.CreateTransfer(bg, resaletest.Holder(sender), tk.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Resale.CancelTransfer(bg, resaletest.Holder(sender), tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resale.AcceptTransfer(bg, salestest.Buyer(), x.Token, "c1"); resaletest.Code(err) != resale.CodeXferEnded {
		t.Fatalf("accept a cancelled transfer: %v", err)
	}
	if v, _ := r.Resale.ViewTransfer(bg, x.Token, "c1", ""); v.State != "cancelled" {
		t.Fatalf("view: %+v", v)
	}
	if got := r.Load(t, tk.ID); got.HolderID != sender.ID || got.Generation != tk.Generation || got.State != tickets.Valid {
		t.Fatalf("ticket changed: %+v", got)
	}
}

// Scenario "Transfer link opened twice": once accepted, the page says so and nothing moves again.
func TestTransferLinkOpenedTwice(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	sender, tk := r.Ticket(t)
	x, _ := r.Resale.CreateTransfer(bg, resaletest.Holder(sender), tk.ID, "")
	friend := salestest.Buyer()
	if _, err := r.Resale.AcceptTransfer(bg, friend, x.Token, "c1"); err != nil {
		t.Fatal(err)
	}
	if v, err := r.Resale.ViewTransfer(bg, x.Token, "c2", ""); err != nil || v.State != "accepted" || v.TicketID != nil {
		t.Fatalf("second open: %+v %v", v, err)
	}
	if _, err := r.Resale.AcceptTransfer(bg, salestest.Buyer(), x.Token, "c2"); resaletest.Code(err) != resale.CodeXferDone {
		t.Fatalf("second accept: %v", err)
	}
	if got := r.Load(t, tk.ID); got.HolderID != friend.ID || got.Generation != tk.Generation+1 {
		t.Fatalf("ticket after the second accept: %+v", got)
	}
}

// A transfer by email only works for an account with that verified email; unknown tokens are not
// found and rate-limited per client; a ticket in a pending transfer cannot be listed.
func TestTransferByEmailAndLinkGuessing(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	sender, tk := r.Ticket(t)
	x, err := r.Resale.CreateTransfer(bg, resaletest.Holder(sender), tk.ID, "Dan@Example.test")
	if err != nil || x.Hint == nil || *x.Hint != "d•••@example.test" {
		t.Fatalf("by email: %+v %v", x, err)
	}
	if n := r.Int(t, "select count(*) from sales.ticket_transfers where recipient_hash like '%example%' or recipient_hint not like '%•••%'"); n != 0 {
		t.Fatal("the address is stored in clear")
	}
	if _, err := r.Resale.List(bg, resaletest.Holder(sender), tk.ID, 20000); resaletest.Code(err) != resale.CodeBlocked {
		t.Fatalf("list during a transfer: %v", err)
	}
	other := checkout.Buyer{ID: salestest.Buyer().ID, Kind: "account", Email: "eve@example.test"}
	if _, err := r.Resale.AcceptTransfer(bg, other, x.Token, "c1"); resaletest.Code(err) != resale.CodeXferEmail {
		t.Fatalf("another email: %v", err)
	}
	dan := checkout.Buyer{ID: salestest.Buyer().ID, Kind: "account", Email: "dan@example.test"}
	if _, err := r.Resale.AcceptTransfer(bg, dan, x.Token, "c1"); err != nil {
		t.Fatalf("the right email: %v", err)
	}
	for i := 0; i < 20; i++ {
		if _, err := r.Resale.ViewTransfer(bg, "AAAAAAAAAAAAAAAAAAAAAA", "guesser", ""); resaletest.Code(err) != resale.CodeXferUnknown {
			t.Fatalf("guess %d: %v", i, err)
		}
	}
	if _, err := r.Resale.ViewTransfer(bg, "AAAAAAAAAAAAAAAAAAAAAB", "guesser", ""); resaletest.Code(err) != resale.CodeRateLimited {
		t.Fatalf("guess 21: %v", err)
	}
}
