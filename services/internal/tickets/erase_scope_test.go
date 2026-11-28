package tickets_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Regression of repro_erase_feed_test.go (review D-c): after "Delete my data" no door feed row
// names the holder (manifest rows carry no name; any older one is scrubbed).
func TestEraseLeavesNoNameInDoorFeed(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	b := salestest.Buyer()
	_, list := x.issued(t, b, ga(1))
	if _, err := x.svc.Personalise(ctx, holder(b), list[0].ID, "Ana Popescu"); err != nil {
		t.Fatal(err)
	}
	// A row written before manifest rows stopped carrying names.
	if _, err := x.Pool.Exec(ctx, `insert into sales.door_feed (organiser_id, event_id, seq, kind, ticket_id, generation, data) values ($1, $2, 999, 'manifest', $3, 1, '{"name":"Ana Popescu"}')`, x.sale.Org, x.sale.Event, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.svc.Erase(ctx, tickets.Person{Sub: b.ID}); err != nil {
		t.Fatal(err)
	}
	if n := x.count(t, "select count(*) from sales.door_feed where data::text like '%Ana Popescu%'"); n != 0 {
		t.Fatalf("%d door feed rows still name the erased holder", n)
	}
}

// Review D-b: a ticket the person held before (now someone else's) keeps its holder; only the
// person's trace (prev_holder_id) goes.
func TestEraseLeavesTheNewHolderAlone(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	a, b := salestest.Buyer(), salestest.Buyer()
	_, list := x.issued(t, a, ga(1))
	if _, err := x.svc.Reissue(ctx, x.sale.Org, list[0].ID, 1, tickets.Change{Reason: "transferred", HolderKind: "account", HolderID: b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.svc.Erase(ctx, tickets.Person{Sub: a.ID}); err != nil {
		t.Fatal(err)
	}
	if n := x.count(t, "select count(*) from sales.tickets where id = $1 and holder_id = $2 and state = 'valid' and prev_holder_id is null", list[0].ID, b.ID); n != 1 {
		t.Fatal("the new holder's ticket was touched, or the old holder's trace kept")
	}
	if c, err := x.svc.CodesFor(ctx, holder(b), list[0].ID); err != nil || len(c.Codes) == 0 {
		t.Fatalf("the new holder lost the codes: %v", err)
	}
}

// Review D-b: one guest id that bought with two emails; erasing the person behind one email
// leaves the other order, its tickets and its saved data alone.
func TestEraseSharedGuestIdTouchesOnlyThePersonsOrders(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	g := salestest.Guest()
	buy := func(email string) *checkout.Order {
		o := x.sale.Hold(t, g, ga(1))
		if _, err := x.Svc.SetDetails(ctx, o, checkout.Details{Name: "N", Email: email}); err != nil {
			t.Fatal(err)
		}
		if out, err := x.Svc.Complete(ctx, x.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil); err != nil || !out.Paid {
			t.Fatal(err)
		}
		if _, err := x.svc.Issue(ctx, x.sale.Org, o.ID); err != nil {
			t.Fatal(err)
		}
		return o
	}
	mine := buy("me@example.test")
	theirs := buy("other@example.test")
	me := salestest.Buyer()
	if _, err := x.svc.Erase(ctx, tickets.Person{Sub: me.ID, Email: "me@example.test"}); err != nil {
		t.Fatal(err)
	}
	if n := x.count(t, "select count(*) from sales.tickets where order_id = $1 and holder_id = $2 and state = 'valid'", theirs.ID, g.ID); n != 1 {
		t.Fatal("the other person's ticket under the shared guest id was erased")
	}
	if n := x.count(t, "select count(*) from sales.orders where id = $1 and buyer_email = 'other@example.test' and buyer_id = $2", theirs.ID, g.ID); n != 1 {
		t.Fatal("the other person's order was erased")
	}
	if n := x.count(t, "select count(*) from sales.tickets where order_id = $1 and holder_kind = 'erased' and state = 'cancelled'", mine.ID); n != 1 {
		t.Fatal("the person's own guest ticket was not erased")
	}
}

// Review D-b: an order paid but not issued yet is in progress: nothing is erased, so an erasure
// can never race the issue; an organiser's team member is refused by the API.
func TestEraseWaitsForIssuing(t *testing.T) {
	x := setup(t)
	ctx := context.Background()
	b := salestest.Buyer()
	x.paid(t, b, ga(1))
	if _, err := x.svc.Erase(ctx, tickets.Person{Sub: b.ID}); code(err) != tickets.CodeLiveOrder {
		t.Fatalf("erase with a paid, unissued order: %v", err)
	}
	if n := x.count(t, "select count(*) from sales.orders where buyer_id = $1", b.ID); n != 1 {
		t.Fatal("something was erased")
	}
}
