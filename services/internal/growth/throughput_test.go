package growth_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// Step 10 review (HIGH 5): the roll-up applies a read of events per transaction. This measures
// orders applied per second in batches of 100 (local Postgres; step 12 measures the deployed path
// with k6) and checks the figures equal the orders.
func TestRollupThroughputInBatches(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	r := newRig(t, 100000, 100)
	const n = 400
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		o := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
		if out, err := r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil); err != nil || !out.Paid {
			t.Fatal(err)
		}
		ids = append(ids, o.ID)
	}
	start := time.Now()
	for i := 0; i < n; i += 100 {
		if _, err := r.app.ApplyMany(bg, r.sale.Org, ids[i:i+100]); err != nil {
			t.Fatal(err)
		}
	}
	d := time.Since(start)
	t.Logf("roll-up: %d orders in %v (%.0f orders/s in batches of 100)", n, d, float64(n)/d.Seconds())
	if s := r.summary(t, false); s.Sales.Orders != n || s.Sales.Tickets != n {
		t.Fatalf("summary %+v", s.Sales)
	}
}
