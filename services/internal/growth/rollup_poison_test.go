package growth_test

// Package: services/internal/growth (copy next to rollup_test.go).
// Review regression (step 10, HIGH 2). Repro: one order whose snapshot cannot be loaded (e.g. an order of a rehearsal that was reset
// or deleted: sales.rehearsal_source() no longer maps it, so LoadVersion is ErrNotFound) makes
// Drift fail on every tick at that order. Run keeps the cursor and `full`, so the cold-start
// backfill never finishes and every order after the poisoned one is never rolled up.

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

func TestReviewPoisonedOrderStopsTheBackfill(t *testing.T) {
	r := newRig(t, 100, 100)
	var os []*checkout.Order
	for i := 0; i < 4; i++ {
		o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
		if out, err := r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil); err != nil || !out.Paid {
			t.Fatal(err)
		}
		os = append(os, o)
	}
	poison := os[0]
	for _, o := range os {
		if o.ID < poison.ID {
			poison = o
		}
	}
	// The poisoned order's snapshot is gone (stand-in for a deleted rehearsal's copy), and its lines
	// carry no ticket flag (held before step 10), so the roll-up would need the snapshot.
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set snapshot_version = 9999 where id = $1", poison.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Pool.Exec(bg, "update sales.order_lines set unit_is_ticket = null where order_id = $1", poison.ID); err != nil {
		t.Fatal(err)
	}
	// Cold start: nothing rolled up yet. Simulate Run's loop for 5 ticks.
	cursor, full := "", true
	for tick := 0; tick < 5; tick++ {
		since := time.Now().Add(-48 * time.Hour)
		if full {
			since = time.Time{}
		}
		next, _, err := r.app.Drift(bg, since, cursor, 500)
		switch {
		case err != nil:
		case next == "":
			cursor, full = "", false
		default:
			cursor = next
		}
	}
	// Fixed: a gone snapshot is permanent (every unit counts as a ticket, logged), so the backfill
	// finishes and every paid order is counted, the poisoned one included.
	s := r.summary(t, false)
	if s.Sales.Orders != 4 || s.Sales.Tickets != 4 || full {
		t.Fatalf("after 5 backstop ticks the dashboard counts %d of the 4 paid orders; backfill still running=%v", s.Sales.Orders, full)
	}
}
