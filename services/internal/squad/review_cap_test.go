// Review regression tests (step 8 review, PR #10).
package squad_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// R1: without sale moments (step 4's maxPerAccount = 6), a leader whose squad fills the cap can
// never cover a seat: seatCap counts the seat being covered twice (as the leader's unpaid squad
// seat in ticketsOf, plus the +1 for the cover).
func TestReviewCoverAtCapWithoutSaleMoments(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 6) // 6 = rules.maxPerAccount in salestest
	if _, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 6); err != nil {
		t.Fatalf("cover of a seat that already counts against the leader refused: %v", err)
	}
}

// R2: with a sale moment (cap per person 4), covering a seat and then cancelling the cover order
// loses the leader's cap entry for that seat: the leader can then exceed the cap.
func TestReviewCoverThenLeaveLosesLeaderCapEntry(t *testing.T) {
	r := newRig(t, 100)
	st := r.env.Open()
	st.QueueOn = false
	st.CapPerPerson, st.CapPerOrder = 4, 4
	sale := r.env.NewSale(t, r.sale, st)
	f := r.env.Admitted(t, sale, onsaletest.NewFan())
	again := func() checkout.Buyer {
		g := onsaletest.NewFan()
		g.Buyer = checkout.Buyer{ID: f.Buyer.ID, Kind: f.Buyer.Kind}
		return r.env.Admitted(t, sale, g).Buyer
	}
	c, err := r.svc.Create(context.Background(), f.Buyer, r.request(4, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, c.LeaderOrderID)
	leader := again()
	cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 4)
	if err != nil {
		t.Fatal(err)
	}
	handled, err := r.svc.Leave(context.Background(), leader, r.order(t, cov.OrderID))
	if err != nil || !handled {
		t.Fatalf("leave: %v %v", handled, err)
	}
	// 1 paid + 3 unpaid seats = 4 = cap: a solo ticket must be refused.
	if _, _, err := r.env.Svc.CreateOrder(context.Background(), again(), r.sale.Request(checkout.Item{ProductID: salestest.ProductGA, Qty: 1}), ""); err == nil {
		t.Fatalf("leader got a 5th unit under a cap of 4 (1 paid + 3 squad seats held + 1 solo)")
	}
}
