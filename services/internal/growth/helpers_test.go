package growth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

// rig is one organiser's published sale with the growth service as the checkout's Promo.
type rig struct {
	env  *salestest.Env
	sale *salestest.Sale
	g    *growth.Service
	app  *growth.Applier
}

func newRig(t *testing.T, arena, plus int64) *rig {
	t.Helper()
	env := salestest.Setup(t)
	g := &growth.Service{Pool: env.Pool}
	env.Svc.Promo = g
	return &rig{env: env, sale: env.NewSale(t, arena, plus), g: g, app: &growth.Applier{Svc: g, Snaps: env.Store}}
}

func (r *rig) hold(t *testing.T, req checkout.CreateRequest) (*checkout.Order, error) {
	t.Helper()
	o, _, err := r.env.Svc.CreateOrder(bg, salestest.Buyer(), req, "")
	return o, err
}

func (r *rig) req(items ...checkout.Item) checkout.CreateRequest { return r.sale.Request(items...) }

func (r *rig) pay(t *testing.T, o *checkout.Order) {
	t.Helper()
	out, err := r.env.Svc.Complete(bg, r.sale.Org, o.ID, "p-"+o.ID[:8], "test", nil)
	if err != nil || !out.Paid {
		t.Fatalf("pay: %v %+v", err, out)
	}
	if _, err := r.app.Apply(bg, r.sale.Org, o.ID); err != nil {
		t.Fatalf("apply: %v", err)
	}
}

func (r *rig) promoter(t *testing.T, name string, bps int) string {
	t.Helper()
	id, err := r.g.CreatePromoter(bg, r.sale.Org, r.sale.Event, growth.NewPromoter{Name: name, Kind: "influencer", CommissionBps: bps})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (r *rig) code(t *testing.T, in growth.NewCode) string {
	t.Helper()
	id, err := r.g.CreateCode(bg, r.sale.Org, r.sale.Event, in)
	if err != nil {
		t.Fatalf("create code: %v", err)
	}
	return id
}

func (r *rig) link(t *testing.T, promoter string) string {
	t.Helper()
	l, err := r.g.CreateLink(bg, r.sale.Org, r.sale.Event, promoter, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l.Slug
}

func code(err error) string {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func ip(v int) *int       { return &v }
func i64(v int64) *int64  { return &v }
func sp(v string) *string { return &v }

func item(product string, qty int) checkout.Item { return checkout.Item{ProductID: product, Qty: qty} }
