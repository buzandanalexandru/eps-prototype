package resale_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

// Every step 9 table is organiser data under forced row-level security: another organiser's scope
// sees none of its rows (the schema test checks the policies of every table).
func TestAnotherOrganiserSeesNothing(t *testing.T) {
	r := resaletest.New(t, 1, 100)
	seller, tk := r.Ticket(t)
	list(t, r, seller, tk, 25000)
	if _, err := r.Waitlist.Join(bg, salestest.Buyer(), waitlist.JoinRequest{EventID: r.Sale.Event, ProductID: salestest.ProductGA}); err != nil {
		t.Fatal(err)
	}
	_, tk2 := r.Ticket(t, salestest.ProductPlus)
	if _, err := r.Resale.CreateTransfer(bg, resaletest.Holder(salestest.Buyer()), tk2.ID, ""); err == nil {
		t.Fatal("someone else transferred a ticket")
	}
	l, err := r.Lottery.Create(bg, r.Sale.Org, r.Sale.Event, "o", lottery.CreateRequest{ProductID: salestest.ProductPlus, Name: "L", OpensAt: time.Now().Add(-time.Hour), ClosesAt: time.Now().Add(time.Hour), Tickets: 5, MaxPerPerson: 1})
	if err != nil {
		t.Fatal(err)
	}
	b := salestest.Buyer()
	b.Email = "x@example.test"
	if _, err := r.Lottery.Register(bg, b, l.ID, 1, "c"); err != nil {
		t.Fatal(err)
	}
	other := r.Env.Env.NewSale(t, 10, 10)
	for _, table := range []string{"resale_listings", "waitlist_entries", "lottery_moments", "lottery_registrations", "ticket_transfers"} {
		var mine, theirs int
		if err := db.WithTx(bg, r.Env.Pool, db.RoleCore, r.Sale.Org, func(tx pgx.Tx) error {
			return tx.QueryRow(bg, "select count(*) from sales."+table).Scan(&mine)
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.WithTx(bg, r.Env.Pool, db.RoleCore, other.Org, func(tx pgx.Tx) error {
			return tx.QueryRow(bg, "select count(*) from sales."+table).Scan(&theirs)
		}); err != nil {
			t.Fatal(err)
		}
		if theirs != 0 || (mine == 0 && table != "ticket_transfers") {
			t.Fatalf("%s: own %d, another organiser sees %d", table, mine, theirs)
		}
	}
	// Another organiser cannot draw or end this lottery.
	if _, err := r.Lottery.End(bg, other.Org, l.ID); resaletest.Code(err) != lottery.CodeNotFound {
		t.Fatalf("another organiser ends the lottery: %v", err)
	}
}

// A rehearsal never resells: its snapshot answers resale off (simulated fans have no tickets).
func TestRehearsalHasNoResale(t *testing.T) {
	rule := &snapshot.ResaleRule{Enabled: true, ClosesAt: "2030-01-01T00:00:00Z"}
	if p := resale.OpenProblem(&snapshot.Snapshot{Rehearsal: true, Rules: snapshot.Rules{Resale: rule}}, rule, time.Now()); p == nil || p.Code != resale.CodeOff {
		t.Fatalf("rehearsal: %v", p)
	}
	if p := resale.OpenProblem(&snapshot.Snapshot{Rules: snapshot.Rules{Resale: rule}}, rule, time.Now()); p != nil {
		t.Fatalf("real sale: %v", p)
	}
}

// A squad seat the leader covered and a friend may still claim cannot be listed, transferred or
// upgraded by the leader.
func TestCoveredSquadSeatIsBlocked(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	leader, tk := r.Ticket(t)
	sq := uuid.NewString()
	r.Exec(t, `insert into sales.squads (id, organiser_id, event_id, snapshot_version, product_id, size, leader_kind, leader_id, state, window_minutes, deadline, check_at, unit_all_in_minor, currency)
		values ($1, $2, $3, 1, $4, 2, 'account', $5, 'active', 30, now() + interval '1 hour', now() + interval '1 hour', 30000, 'RON')`, sq, r.Sale.Org, r.Sale.Event, salestest.ProductGA, leader.ID)
	r.Exec(t, `insert into sales.squad_seats (organiser_id, squad_id, seat_no, hold_ref, order_id, covered) values ($1, $2, 2, $3, $4, true)`, r.Sale.Org, sq, tk.OrderID, tk.OrderID)
	if _, err := r.Resale.List(bg, resaletest.Holder(leader), tk.ID, 20000); resaletest.Code(err) != resale.CodeBlocked || resaletest.Data(err, "reason") != "squad_cover" {
		t.Fatalf("list a covered seat: %v", err)
	}
	if _, err := r.Resale.CreateTransfer(bg, resaletest.Holder(leader), tk.ID, ""); resaletest.Code(err) != resale.CodeBlocked {
		t.Fatalf("transfer a covered seat: %v", err)
	}
	if _, err := r.Upgrade.Start(bg, leader, tk.ID, salestest.ProductPlus, "en"); err == nil {
		t.Fatal("upgrade of a covered seat")
	}
	// Once the friend claimed it, it is theirs to resell (no longer the leader's).
	r.Exec(t, "update sales.squad_seats set claimed_by = 'friend' where squad_id = $1", sq)
	list(t, r, leader, tk, 20000)
}

// Erasure of a seller after a sale: their listings, transfers and waitlist places lose the
// person's id (a sold listing keeps its amounts and payout entry); the buyer's ticket is untouched.
func TestErasureOfSellerAfterSale(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 28000)
	buyer := salestest.Buyer()
	o := buy(t, r, buyer, l)
	if out := r.Complete(t, o.ID); !out.Paid {
		t.Fatal(out)
	}
	_, tk2 := r.Ticket(t)
	_ = tk2
	if _, err := r.Tickets.Erase(bg, tickets.Person{Sub: seller.ID}); err != nil {
		t.Fatalf("erase: %v", err)
	}
	if n := r.Int(t, "select count(*) from sales.resale_listings where seller_id = $1", seller.ID); n != 0 {
		t.Fatalf("seller id kept on %d listings", n)
	}
	if s := r.Str(t, "select state || ':' || price_minor || ':' || (payout_entry_id is not null) from sales.resale_listings where id = $1", l.ID); s != "sold:28000:true" {
		t.Fatalf("sold listing after erasure: %s", s)
	}
	if got := r.Load(t, tk.ID); got.HolderID != buyer.ID || got.State != tickets.Valid || got.PrevHolderID != nil {
		t.Fatalf("buyer's ticket after the seller's erasure: %+v", got)
	}
	var _ = checkout.KindResale
}
