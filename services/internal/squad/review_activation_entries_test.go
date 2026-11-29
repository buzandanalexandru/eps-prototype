// Review regression tests (step 8 review, PR #10).
package squad_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// R3: a seat released while the squad is forming gets its leader cap entry back at activation
// (afterSettle re-holds every seat's entry), so the leader is over-counted until the squad ends.
func TestReviewActivationRestoresReleasedSeatEntry(t *testing.T) {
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
	if _, err := r.svc.Release(context.Background(), f.Buyer, c.Squad.ID, 4); err != nil {
		t.Fatal(err)
	}
	r.complete(t, c.LeaderOrderID)
	// 1 paid + 2 unpaid seats = 3 of 4: one solo ticket must be allowed.
	if _, _, err := r.env.Svc.CreateOrder(context.Background(), again(), r.sale.Request(checkout.Item{ProductID: salestest.ProductGA, Qty: 1}), ""); err != nil {
		t.Fatalf("solo ticket refused although the leader holds 3 of 4: %v", err)
	}
}
