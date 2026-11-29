package growth_test

// Package: services/internal/growth (copy next to codes_test.go).
// Repro: a 1-use code. Fan A's hold with it expires (its use goes back), fan B holds and pays with
// it, then A's late provider success revives A's expired order (checkout.Complete re-takes stock
// for an expired order) without re-checking the code's limit: two paid orders on a 1-use code.

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/jackc/pgx/v5"
)

func TestReviewLatePaymentOverrunsTheCodeLimit(t *testing.T) {
	r := newRig(t, 100, 100)
	id := r.code(t, growth.NewCode{Code: "ONCE1", Kind: "discount", PercentBps: ip(5000), MaxUses: ip(1)})
	req := r.req(item(salestest.ProductGA, 1))
	req.PromoCode = "ONCE1"
	a, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	r.sale.SetHoldDeadline(t, a.ID, time.Now().Add(-time.Minute))
	if _, err := r.env.Svc.Expire(bg, r.sale.Org, a.ID); err != nil {
		t.Fatal(err)
	}
	b, err := r.hold(t, req)
	if err != nil {
		t.Fatalf("B should get the freed use: %v", err)
	}
	if out, err := r.env.Svc.Complete(bg, r.sale.Org, b.ID, "p-b", "test", nil); err != nil || !out.Paid {
		t.Fatal(err)
	}
	// A's payment succeeds late at the provider.
	out, err := r.env.Svc.Complete(bg, r.sale.Org, a.ID, "p-a-late", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.WithTx(bg, r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(bg, `select count(*) from sales.orders where code_id = $1 and state in ('paid','issued')`, id).Scan(&n)
	})
	if n > 1 {
		t.Fatalf("%d paid orders carry a 1-use code (late success outcome %+v)", n, out)
	}
}
