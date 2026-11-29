package resale_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// R4: a listing made while resale was open keeps selling after resale closed (2 h before start).
func TestReviewBuyAfterResaleClosed(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	seller, tk := r.Ticket(t)
	l := list(t, r, seller, tk, 20000)
	r.Policy = &snapshot.ResaleRule{Enabled: true, ClosesAt: "2020-01-01T00:00:00.000Z", FeeMinor: resaletest.Fee}
	r.Publish(t)
	_, pub, _ := r.Resale.Public(bg, r.Sale.Event)
	t.Logf("public listings after close: %d", len(pub))
	o := buy(t, r, salestest.Buyer(), l)
	out := r.Complete(t, o.ID)
	t.Logf("paid after close: %v refund %v", out.Paid, out.Refund)
	if out.Paid {
		t.Errorf("BUG: resale sale completed after resale closed")
	}
}
