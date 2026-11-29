package upgrade_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/upgrade"
)

// Review 28: a chained upgrade (GA to VIP, then VIP back to GA) takes the VIP unit off the first
// upgrade order (which holds it), never off the ticket's sale order; each return is recorded in
// the paid transaction and marked returned once given back.
func TestReviewChainedUpgradeDraws(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	r.Upgrades = append(r.Upgrades, snapshot.UpgradePath{FromProductID: salestest.ProductPlus, ToProductID: salestest.ProductGA, FeeMinor: resaletest.UpFee})
	r.Publish(t)
	b, tk := r.Ticket(t)
	first, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en")
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Complete(t, first.ID); !out.Paid {
		t.Fatalf("first: %+v", out)
	}
	second, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductGA, "en")
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Complete(t, second.ID); !out.Paid {
		t.Fatalf("second: %+v", out)
	}
	if d := r.Int(t, "select coalesce((draws->>$2)::bigint, 0) from sales.orders where id = $1", first.ID, salestest.PoolPlus); d != 0 {
		t.Fatalf("the first upgrade order still draws VIP: %d", d)
	}
	if n := r.Int(t, "select count(*) from sales.upgrade_returns where order_id in ($1, $2) and returned_at is not null", first.ID, second.ID); n != 2 {
		t.Fatalf("returns marked: %d", n)
	}
	if n, err := r.Upgrade.ReturnDue(bg); err != nil || n != 0 {
		t.Fatalf("nothing left to retry: %d %v", n, err)
	}
}

// Review 28: a return a crash left behind is retried by the worker once, and a rebuild marks the
// returns it already counts so they are never given back twice.
func TestReviewReturnRetriedAndRebuildMarks(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	o, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en")
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Complete(t, o.ID); !out.Paid {
		t.Fatal(out)
	}
	// As if the process stopped before After: the row is not returned (and the marker absent).
	r.Exec(t, "update sales.upgrade_returns set returned_at = null, created_at = now() - interval '1 minute' where order_id = $1", o.ID)
	if err := r.Env.Svc.Rebuild(bg, r.Sale.Org, r.Sale.Event); err != nil {
		t.Fatal(err)
	}
	before := r.Sale.Used(t)
	if n := r.Int(t, "select count(*) from sales.upgrade_returns where order_id = $1 and returned_at is not null", o.ID); n != 1 {
		t.Fatal("the rebuild did not mark the return")
	}
	r.Exec(t, "update sales.upgrade_returns set returned_at = null where order_id = $1", o.ID)
	if n, err := r.Upgrade.ReturnDue(bg); err != nil || n != 1 {
		t.Fatalf("retry: %d %v", n, err)
	}
	time.Sleep(50 * time.Millisecond)
	if after := r.Sale.Used(t); after[salestest.PoolArena] != before[salestest.PoolArena] {
		t.Fatalf("a marked return moved the counters: %v -> %v", before, after)
	}
}

// Review 3 and 28: no upgrade into a product a lottery holds (no offer either), none after
// upgrades closed; review 1: an upgrade is never paid by instalments.
func TestReviewUpgradeGates(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	l, err := r.Lottery.Create(bg, r.Sale.Org, r.Sale.Event, "organiser-1", lottery.CreateRequest{ProductID: salestest.ProductPlus, Name: "VIP lottery",
		OpensAt: time.Now().Add(-time.Hour), ClosesAt: time.Now().Add(time.Hour), Tickets: 5, MaxPerPerson: 2})
	if err != nil {
		t.Fatal(err)
	}
	if it := item(t, r, b, tk.ID); len(it.Upgrades) != 0 {
		t.Fatalf("offer into a lottery product: %+v", it.Upgrades)
	}
	if _, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en"); resaletest.Code(err) != upgrade.CodeLottery {
		t.Fatalf("start into a lottery product: %v", err)
	}
	if _, err := r.Lottery.End(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	o, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en")
	if err != nil {
		t.Fatal(err)
	}
	if off, err := r.Env.Svc.Offer(bg, o); err != nil || off != nil {
		t.Fatalf("instalment offer on an upgrade: %+v %v", off, err)
	}
	if out := r.CompleteWith(t, o.ID, "instalments", 1000); out.Paid || !out.Refund {
		t.Fatalf("an instalment deposit completed an upgrade: %+v", out)
	}
	if r.Load(t, tk.ID).ProductID != salestest.ProductGA {
		t.Fatal("upgraded on a deposit")
	}
	r.Policy = &snapshot.ResaleRule{Enabled: true, ClosesAt: "2020-01-01T00:00:00.000Z", FeeMinor: resaletest.Fee}
	r.Publish(t)
	if _, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en"); resaletest.Code(err) != upgrade.CodeClosed {
		t.Fatalf("start after upgrades closed: %v", err)
	}
	_ = checkout.KindUpgrade
}
