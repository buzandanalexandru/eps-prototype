package squad_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/fakepsp"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func TestMain(m *testing.M) { testdb.Main(m) }

// rig is squad buy over the real checkout, the on-sale gate, the sharded inventory, the tickets
// service and two simulated providers across HTTP.
type rig struct {
	env     *onsaletest.Env
	sale    *salestest.Sale
	svc     *squad.Service
	pay     *payments.Service
	tickets *tickets.Service
	psp     map[string]*fakepsp.Provider
	window  int
	price   int64 // GA's face price (minor units)
}

func newRig(t *testing.T, stock int64) *rig {
	t.Helper()
	env := onsaletest.Setup(t)
	r := &rig{env: env, psp: map[string]*fakepsp.Provider{}, window: 30, price: 53900}
	r.sale = env.Env.NewSale(t, stock, 100)
	r.publish(t)
	r.pay = &payments.Service{Pool: env.Pool, Checkout: env.Svc, Providers: map[string]payments.Provider{}, Breaker: &payments.Breaker{Redis: env.Redis}, Log: env.Log}
	hooks := &payments.Webhooks{Svc: r.pay, Secrets: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/webhooks/psp/{provider}", hooks.Handle)
	core := httptest.NewServer(mux)
	r.pay.WebhookURL = func(p string) string { return core.URL + "/v1/webhooks/psp/" + p }
	var servers []*httptest.Server
	for _, id := range []string{"a", "b"} {
		p := &fakepsp.Provider{ID: id, APIKey: "k", AdminToken: "admin", WebhookSecret: []byte("whsec-" + id), Redis: env.Redis, RetryBase: 20 * time.Millisecond}
		m := http.NewServeMux()
		p.Routes(m)
		s := httptest.NewServer(m)
		p.PublicURL = s.URL + "/" + id
		r.psp[id] = p
		servers = append(servers, s)
		r.pay.Providers[id] = &payments.HTTPProvider{ID: id, BaseURL: s.URL, APIKey: "k", Timeout: 700 * time.Millisecond}
		hooks.Secrets[id] = []byte("whsec-" + id)
		if err := p.SetKnobs(context.Background(), r.sale.Org, fakepsp.Knobs{OutageMode: "hang"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range r.psp {
			p.Wait()
		}
		for _, s := range servers {
			s.Close()
		}
		core.Close()
	})
	r.svc = &squad.Service{Pool: env.Pool, Checkout: env.Svc, Snaps: env.Store, Gate: env.Gate, Seats: env.Gate, Caps: env.Caps, Redis: env.Redis,
		LinkKey: []byte("link-key"), Log: env.Log, Ended: env.Svc.Ended}
	env.Svc.SquadPaid = r.svc.SettleOrder
	r.tickets = &tickets.Service{Pool: env.Pool, Snaps: env.Store, Links: env.Svc.Links, Redis: env.Redis, Log: env.Log, IdentitySecret: []byte("test-secret")}
	return r
}

// publish makes the next snapshot version live with squad buy on (r.window) and GA at r.price.
func (r *rig) publish(t *testing.T) {
	t.Helper()
	win, price := r.window, r.price
	r.sale.Publish(t, func(doc map[string]any) {
		if win > 0 {
			doc["rules"].(map[string]any)["squad"] = map[string]any{"enabled": true, "windowMinutes": win}
		}
		for _, p := range doc["products"].([]any) {
			pm := p.(map[string]any)
			if pm["productId"] == salestest.ProductGA {
				st := pm["priceSteps"].([]any)[0].(map[string]any)
				fee := price / 40
				st["faceMinor"], st["fanFeeMinor"], st["allInMinor"], st["organiserNetMinor"] = price, fee, price+fee, price
			}
		}
	})
}

func (r *rig) request(size int, name string) squad.CreateRequest {
	return squad.CreateRequest{EventID: r.sale.Event, Version: r.sale.Version, ProductID: salestest.ProductGA, Size: size, LeaderName: name, Locale: "en"}
}

// start creates a squad of size for a fresh leader and returns the leader and the squad.
func (r *rig) start(t *testing.T, size int) (checkout.Buyer, *squad.Created) {
	t.Helper()
	b := salestest.Buyer()
	c, err := r.svc.Create(context.Background(), b, r.request(size, "Ana"), "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return b, c
}

// complete confirms a payment for an order as a provider success would (the stock, the cap ledger
// and the paid state in one transaction, then the squad is settled).
func (r *rig) complete(t *testing.T, orderID string) checkout.Outcome {
	t.Helper()
	out, err := r.env.Svc.Complete(context.Background(), r.sale.Org, orderID, "pay-"+orderID[:8], "test payment", nil)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	return out
}

// active starts a squad and pays the leader's share.
func (r *rig) active(t *testing.T, size int) (checkout.Buyer, *squad.Created) {
	t.Helper()
	b, c := r.start(t, size)
	if out := r.complete(t, c.LeaderOrderID); !out.Paid {
		t.Fatalf("leader not paid: %+v", out)
	}
	return b, c
}

func (r *rig) view(t *testing.T, b checkout.Buyer, id string) *squad.View {
	t.Helper()
	v, err := r.svc.View(context.Background(), b, id)
	if err != nil {
		t.Fatalf("view: %v", err)
	}
	return v
}

// links are the leader's seat links by seat number.
func (r *rig) links(t *testing.T, leader checkout.Buyer, id string) map[int]string {
	t.Helper()
	out := map[int]string{}
	for _, s := range r.view(t, leader, id).Seats {
		if s.Link != "" {
			out[s.No] = s.Link
		}
	}
	return out
}

func (r *rig) join(t *testing.T, b checkout.Buyer, token, name string) *squad.Joined {
	t.Helper()
	j, err := r.svc.Join(context.Background(), b, token, "test-client", name)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	return j
}

func (r *rig) order(t *testing.T, id string) *checkout.Order {
	t.Helper()
	o, err := r.env.Svc.GetIn(context.Background(), r.sale.Org, id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func (r *rig) settle(t *testing.T, id string) {
	t.Helper()
	if err := r.svc.Settle(context.Background(), r.sale.Org, id); err != nil {
		t.Fatalf("settle: %v", err)
	}
}

// pastDeadline moves a squad's deadline (and its unpaid seat orders' holds) into the past, as the
// migrating owner: Postgres's clock decides expiry.
func (r *rig) pastDeadline(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	if _, err := r.env.Pool.Exec(ctx, "update sales.squads set deadline = now() - interval '1 second', check_at = now() - interval '1 second' where id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Pool.Exec(ctx, `update sales.orders set hold_expires_at = now() - interval '1 second', hold_base_expires_at = now() - interval '1 second'
		where squad_id = $1 and state in ('held', 'payment_failed')`, id); err != nil {
		t.Fatal(err)
	}
}

// used is the GA pool's units sold plus held.
func (r *rig) used(t *testing.T) int64 {
	t.Helper()
	return r.sale.Used(t)[salestest.PoolArena]
}

func (r *rig) events(t *testing.T, typ string) int {
	t.Helper()
	var n int
	err := db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "select count(*) from sales.outbox where type = $1", typ).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// press is one Pay press on the simulated provider.
func (r *rig) press(t *testing.T, b checkout.Buyer, o *checkout.Order, key string, plan string) (*payments.PayResult, error) {
	t.Helper()
	return r.pay.Pay(context.Background(), b, o, payments.PayRequest{Method: payments.HostedCard, Plan: plan, ReturnURL: "https://shop.example.test/s/x/en/checkout?order=" + o.ID}, key)
}

// pagePost chooses an outcome on the provider's hosted page.
func pagePost(t *testing.T, actionURL, outcome string) {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.PostForm(actionURL, url.Values{"outcome": {outcome}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func (r *rig) waitState(t *testing.T, orderID, state string) *checkout.Order {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if o := r.order(t, orderID); o.State == state {
			return o
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("order %s is %s, want %s", orderID, r.order(t, orderID).State, state)
	return nil
}

// details gives a seat order contact details (the checkout asks them before payment).
func (r *rig) details(t *testing.T, orderID string) *checkout.Order {
	t.Helper()
	return r.sale.Details(t, r.order(t, orderID))
}

func code(err error) string {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func data(err error, k string) any {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Data[k]
	}
	return nil
}

func seatStatus(v *squad.View, no int) string {
	for _, s := range v.Seats {
		if s.No == no {
			return s.Status
		}
	}
	return ""
}

// waitSquad waits for a squad to reach a state (the core settles it right after the payment's
// transaction, which a test may see first).
func (r *rig) waitSquad(t *testing.T, leader checkout.Buyer, id, state string) *squad.View {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v := r.view(t, leader, id)
		if v.State == state || time.Now().After(deadline) {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
}
