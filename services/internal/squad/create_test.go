package squad_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
)

// Scenario "Squad buy switched off": no squad on a sale whose snapshot has it off.
func TestSquadOffRefused(t *testing.T) {
	r := newRig(t, 100)
	r.window = 0
	r.publish(t)
	_, err := r.svc.Create(context.Background(), salestest.Buyer(), r.request(4, "Ana"), "")
	if code(err) != apperr.SquadOff {
		t.Fatalf("want %s, got %v", apperr.SquadOff, err)
	}
	if u := r.used(t); u != 0 {
		t.Fatalf("stock taken: %d", u)
	}
}

// Scenario "Window comes from the snapshot": a squad started on the live version keeps that
// version's window, whatever a later draft says, until the next publish.
func TestWindowComesFromTheSnapshot(t *testing.T) {
	r := newRig(t, 100)
	r.window = 45
	r.publish(t)
	// A draft change is not live: only a publish changes the snapshot, so a squad started now has 45.
	leader, c := r.active(t, 2)
	if v := r.view(t, leader, c.Squad.ID); v.WindowMinutes != 45 || v.State != squad.Active {
		t.Fatalf("active squad %+v", v)
	}
	if c.Squad.WindowMinutes != 45 {
		t.Fatalf("window %d", c.Squad.WindowMinutes)
	}
	r.window = 90
	r.publish(t)
	_, c2 := r.start(t, 2)
	if c2.Squad.WindowMinutes != 90 {
		t.Fatalf("after publish: window %d", c2.Squad.WindowMinutes)
	}
}

// Scenario "Squad of four".
func TestSquadOfFour(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.start(t, 4)
	if c.Squad.State != squad.Forming || c.Squad.Size != 4 || len(c.Squad.Seats) != 4 {
		t.Fatalf("squad %+v", c.Squad)
	}
	if u := r.used(t); u != 4 {
		t.Fatalf("stock left should drop by 4, used %d", u)
	}
	o := r.order(t, c.LeaderOrderID)
	if o.BuyerID != leader.ID || o.State != checkout.Held || o.SquadID == nil || o.TotalMinor != c.Squad.UnitAllInMinor {
		t.Fatalf("leader order %+v", o)
	}
	if links := r.links(t, leader, c.Squad.ID); len(links) != 3 || links[1] != "" {
		t.Fatalf("links %v", links)
	}
	if n := r.events(t, "squad.created"); n != 1 {
		t.Fatalf("squad.created %d", n)
	}
}

// Scenario "Not enough stock": nothing held, the fan is told how many are left.
func TestNotEnoughStock(t *testing.T) {
	r := newRig(t, 3)
	_, err := r.svc.Create(context.Background(), salestest.Buyer(), r.request(4, "Ana"), "")
	if code(err) != apperr.SquadShort || data(err, "left") != 3 {
		t.Fatalf("want %s with left 3, got %v", apperr.SquadShort, err)
	}
	if u := r.used(t); u != 0 {
		t.Fatalf("units held: %d", u)
	}
	// A squad of 3 then works (after the inventory's 250 ms "nothing free" hint).
	time.Sleep(300 * time.Millisecond)
	if _, err := r.svc.Create(context.Background(), salestest.Buyer(), r.request(3, "Ana"), ""); err != nil {
		t.Fatal(err)
	}
}

// Scenario "Over the leader's cap": a fan with a cap of 4 who holds 2 starts a squad of 4.
func TestOverTheLeadersCap(t *testing.T) {
	r := newRig(t, 100)
	st := r.env.Open()
	st.QueueOn = false
	st.CapPerPerson, st.CapPerOrder = 4, 4
	sale := r.env.NewSale(t, r.sale, st)
	f := r.env.Admitted(t, sale, onsaletest.NewFan())
	o := r.sale.Hold(t, f.Buyer, checkout.Item{ProductID: salestest.ProductGA, Qty: 2})
	r.complete(t, o.ID)
	// A paid order used its pass: the fan gets a new one from the waiting room.
	again := func() checkout.Buyer {
		g := onsaletest.NewFan()
		g.Buyer = checkout.Buyer{ID: f.Buyer.ID, Kind: f.Buyer.Kind}
		return r.env.Admitted(t, sale, g).Buyer
	}
	_, err := r.svc.Create(context.Background(), again(), r.request(4, "Ana"), "")
	if code(err) != apperr.CapReached || data(err, "left") != 2 {
		t.Fatalf("want %s with 2 left, got %v", apperr.CapReached, err)
	}
	if u := r.used(t); u != 2 {
		t.Fatalf("units: %d", u)
	}
	// Unpaid seats count against the leader: a squad of 2 fills the cap (2 paid, the leader's own
	// seat paid, the friend's seat unpaid), so a solo ticket is refused.
	c, err := r.svc.Create(context.Background(), again(), r.request(2, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, c.LeaderOrderID)
	if _, _, err := r.env.Svc.CreateOrder(context.Background(), again(), r.sale.Request(checkout.Item{ProductID: salestest.ProductGA, Qty: 1}), ""); code(err) != apperr.CapReached {
		t.Fatalf("a solo hold above the cap: %v", err)
	}
}

// Scenario "No queue pass": refused like any checkout without a pass.
func TestNoQueuePass(t *testing.T) {
	r := newRig(t, 100)
	r.env.NewSale(t, r.sale, r.env.Open())
	_, err := r.svc.Create(context.Background(), salestest.Buyer(), r.request(4, "Ana"), "")
	if code(err) != apperr.PassRequired {
		t.Fatalf("want %s, got %v", apperr.PassRequired, err)
	}
	if u := r.used(t); u != 0 {
		t.Fatalf("units: %d", u)
	}
	// With a pass it works, and the leader's order carries the pass.
	sale, _ := r.env.Sales.Live(context.Background(), r.sale.Org, r.sale.Event)
	f := r.env.Admitted(t, &sale[0], onsaletest.NewFan())
	c, err := r.svc.Create(context.Background(), f.Buyer, r.request(4, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	if o := r.order(t, c.LeaderOrderID); o.SaleID == nil || *o.SaleID != sale[0].ID {
		t.Fatalf("leader order sale %v", o.SaleID)
	}
}

// Task 1.1: another organiser cannot read a squad (row-level security).
func TestSquadsAreOrganiserScoped(t *testing.T) {
	r := newRig(t, 100)
	_, c := r.start(t, 2)
	other := r.env.Env.NewSale(t, 10, 10)
	var n int
	err := db.WithTx(context.Background(), r.env.Pool, db.RoleCore, other.Org, func(tx pgx.Tx) error {
		if err := tx.QueryRow(context.Background(), "select count(*) from sales.squads where id = $1", c.Squad.ID).Scan(&n); err != nil {
			return err
		}
		var m int
		if err := tx.QueryRow(context.Background(), "select count(*) from sales.squad_seats where squad_id = $1", c.Squad.ID).Scan(&m); err != nil {
			return err
		}
		n += m
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("another organiser read %d squad rows", n)
	}
}

// A repeat with the same idempotency key returns the same squad (a double click on Start).
func TestCreateIsIdempotent(t *testing.T) {
	r := newRig(t, 100)
	b := salestest.Buyer()
	c1, err := r.svc.Create(context.Background(), b, r.request(3, "Ana"), "squad-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := r.svc.Create(context.Background(), b, r.request(3, "Ana"), "squad-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	if c1.Squad.ID != c2.Squad.ID || r.used(t) != 3 {
		t.Fatalf("second squad %s / %s, used %d", c1.Squad.ID, c2.Squad.ID, r.used(t))
	}
}

// A simulated fan or a rehearsal never starts a squad (step 6 rules).
func TestSimulatedFanRefused(t *testing.T) {
	r := newRig(t, 100)
	b := salestest.Guest()
	b.Sim = &checkout.SimBuyer{Rehearsal: r.sale.Event, Run: "run"}
	if _, err := r.svc.Create(context.Background(), b, r.request(2, "Bot"), ""); code(err) != apperr.SimRefused {
		t.Fatalf("got %v", err)
	}
}

// A rehearsal snapshot never offers squad buy, whatever its source event says (step 6 rules).
func TestRehearsalSnapshotOffersNoSquads(t *testing.T) {
	on := &snapshot.Snapshot{Rules: snapshot.Rules{Squad: &snapshot.SquadRule{Enabled: true, WindowMinutes: 45}}}
	if squad.Window(on) != 45 {
		t.Fatalf("window %d", squad.Window(on))
	}
	on.Rehearsal = true
	if squad.Window(on) != 0 {
		t.Fatal("a rehearsal offers squads")
	}
}
