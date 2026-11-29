package upgrade_test

import (
	"context"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
	"github.com/buzandanalexandru/eps-prototype/services/internal/upgrade"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

func item(t *testing.T, r *resaletest.Rig, b checkout.Buyer, id string) *tickets.Item {
	t.Helper()
	e, err := r.Tickets.TicketFor(bg, resaletest.Holder(b), id)
	if err != nil {
		t.Fatal(err)
	}
	return e.Items[0]
}

// Scenario "GA to VIP": a 300 RON GA ticket upgraded to VIP at 550 RON with a 20 RON fee: the
// holder pays 270 RON; the ticket becomes VIP at a new generation with its name kept, its face
// value becomes 550 RON, VIP stock drops by one and GA stock rises by one.
func TestGAToVIP(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	r.Exec(t, "update sales.tickets set holder_name = 'Ana Pop' where id = $1", tk.ID)
	it := item(t, r, b, tk.ID)
	if len(it.Upgrades) != 1 || it.Upgrades[0].ToProductID != salestest.ProductPlus || it.Upgrades[0].PriceMinor != 27000 {
		t.Fatalf("upgrade action: %+v", it.Upgrades)
	}
	before := r.Sale.Used(t)
	o, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en")
	if err != nil || o.TotalMinor != 27000 || o.Kind != checkout.KindUpgrade {
		t.Fatalf("start: %+v %v", o, err)
	}
	if out := r.Complete(t, o.ID); !out.Paid {
		t.Fatalf("pay: %+v", out)
	}
	got := r.Load(t, tk.ID)
	if got.ProductID != salestest.ProductPlus || got.Generation != tk.Generation+1 || got.HolderName == nil || *got.HolderName != "Ana Pop" || got.HolderID != b.ID {
		t.Fatalf("upgraded ticket: %+v", got)
	}
	if it := item(t, r, b, tk.ID); it.FaceMinor != 55000 {
		t.Fatalf("face value: %d", it.FaceMinor)
	}
	if o := r.Order(t, o.ID); o.State != checkout.Issued {
		t.Fatalf("upgrade order: %s", o.State)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		after := r.Sale.Used(t)
		if after[salestest.PoolPlus] == before[salestest.PoolPlus]+1 && after[salestest.PoolArena] == before[salestest.PoolArena]-1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stock: before %v after %v", before, after)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A rebuild from Postgres agrees (the original order's draws gave its unit back).
	if d := r.Int(t, "select coalesce((draws->>$2)::bigint, 0) from sales.orders where id = $1", tk.OrderID, salestest.PoolArena); d != 0 {
		t.Fatalf("original order still draws %d", d)
	}
	if f := r.Feed(t, tk.ID); f[len(f)-2] != "revoked:upgraded" || f[len(f)-1] != "manifest" {
		t.Fatalf("feed: %v", f)
	}
}

// Scenario "VIP sells out during the upgrade": the last unit goes to someone else first; the
// upgrade is refused before any charge and the ticket stays GA.
func TestVIPSoldOut(t *testing.T) {
	r := resaletest.New(t, 100, 1)
	b, tk := r.Ticket(t)
	if it := item(t, r, b, tk.ID); len(it.Upgrades) != 1 {
		t.Fatalf("upgrade offered with stock: %+v", it.Upgrades)
	}
	r.Paid(t, salestest.Buyer(), checkout.Item{ProductID: salestest.ProductPlus, Qty: 1})
	if it := item(t, r, b, tk.ID); len(it.Upgrades) != 0 {
		t.Fatalf("upgrade offered without stock: %+v", it.Upgrades)
	}
	if _, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en"); resaletest.Code(err) != upgrade.CodeSoldOut {
		t.Fatalf("start: %v", err)
	}
	if n := r.Int(t, "select count(*) from sales.orders where kind = 'upgrade'"); n != 0 {
		t.Fatalf("upgrade orders: %d", n)
	}
	if got := r.Load(t, tk.ID); got.ProductID != salestest.ProductGA || got.Generation != tk.Generation {
		t.Fatalf("ticket changed: %+v", got)
	}
}

// Scenario "Ticket cannot be upgraded": on an unfinished instalment plan, listed for resale,
// suspended or already admitted, no Upgrade action is shown and the API refuses.
func TestTicketCannotBeUpgraded(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	cases := map[string]func(tk *tickets.Ticket, b checkout.Buyer){
		"instalments": func(tk *tickets.Ticket, _ checkout.Buyer) {
			r.Exec(t, "insert into sales.instalment_plans (organiser_id, order_id, state, deposit_minor, total_minor) values ($1, $2, 'active', 1000, 30000)", r.Sale.Org, tk.OrderID)
		},
		"listed": func(tk *tickets.Ticket, b checkout.Buyer) {
			if _, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 20000); err != nil {
				t.Fatal(err)
			}
		},
		"suspended": func(tk *tickets.Ticket, _ checkout.Buyer) {
			r.Exec(t, "update sales.tickets set state = 'suspended' where id = $1", tk.ID)
		},
		"admitted": func(tk *tickets.Ticket, _ checkout.Buyer) {
			r.Exec(t, `insert into sales.door_devices (id, organiser_id, event_id, gate, created_by) values (gen_random_uuid(), $1, $2, 'A', 's')`, r.Sale.Org, r.Sale.Event)
			r.Exec(t, `insert into sales.ticket_scans (organiser_id, id, event_id, ticket_id, generation, device_id, gate, scanned_at, result)
				select $1, gen_random_uuid(), $2, $3, 1, id, 'A', now(), 'admitted' from sales.door_devices where event_id = $2 limit 1`, r.Sale.Org, r.Sale.Event, tk.ID)
		},
	}
	for name, block := range cases {
		b, tk := r.Ticket(t)
		block(tk, b)
		if it := item(t, r, b, tk.ID); len(it.Upgrades) != 0 {
			t.Fatalf("%s: upgrade shown: %+v", name, it.Upgrades)
		}
		if _, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en"); resaletest.Code(err) != upgrade.CodeBlocked {
			t.Fatalf("%s: start: %v", name, err)
		}
	}
}
