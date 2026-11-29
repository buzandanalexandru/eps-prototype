// Package resaletest builds step 9's services over a published sale for the resale, waitlist,
// lottery and upgrade tests: the real checkout with the on-sale gate (caps per person), the sharded
// inventory, the tickets service, two simulated providers across HTTP (charges and
// pre-authorisations), and resale, transfers, the waitlist, lotteries and upgrades wired as the
// core wires them. Used by tests only.
package resaletest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/fakepsp"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
	"github.com/buzandanalexandru/eps-prototype/services/internal/upgrade"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

// Prices of the rig's sale (minor units): GA is 300 RON all-in, GA Plus (the "VIP") 550 RON.
const (
	GAAllIn  = 30000
	VIPAllIn = 55000
	Fee      = 1500 // the published resale fee (15 RON)
	UpFee    = 2000 // the GA to VIP upgrade fee (20 RON)
)

// Rig is step 9 over one published sale.
type Rig struct {
	Env      *onsaletest.Env
	Sale     *salestest.Sale
	Pay      *payments.Service
	PSP      map[string]*fakepsp.Provider
	Tickets  *tickets.Service
	Resale   *resale.Service
	Upgrade  *upgrade.Service
	Lottery  *lottery.Service
	Waitlist *waitlist.Service
	// Policy is the published resale policy (nil: resale off); Upgrades the published paths.
	Policy   *snapshot.ResaleRule
	Upgrades []snapshot.UpgradePath
	GAPrice  int64
}

// New builds the rig: an Arena pool of arena units (GA and GA Plus draw on it) and a GA Plus pool
// of plus units; resale on until 2 hours before the event, fee 15 RON; GA to GA Plus for 20 RON.
func New(t *testing.T, arena, plus int64) *Rig {
	t.Helper()
	env := onsaletest.Setup(t)
	r := &Rig{Env: env, PSP: map[string]*fakepsp.Provider{}, GAPrice: GAAllIn}
	r.Sale = env.Env.NewSale(t, arena, plus)
	r.Policy = &snapshot.ResaleRule{Enabled: true, ClosesAt: "2027-07-15T12:00:00.000Z", FeeMinor: Fee}
	r.Upgrades = []snapshot.UpgradePath{{FromProductID: salestest.ProductGA, ToProductID: salestest.ProductPlus, FeeMinor: UpFee}}
	r.Publish(t)
	r.Pay = &payments.Service{Pool: env.Pool, Checkout: env.Svc, Providers: map[string]payments.Provider{}, Breaker: &payments.Breaker{Redis: env.Redis}, Log: env.Log, Preferred: "a"}
	hooks := &payments.Webhooks{Svc: r.Pay, Secrets: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/webhooks/psp/{provider}", hooks.Handle)
	core := httptest.NewServer(mux)
	r.Pay.WebhookURL = func(p string) string { return core.URL + "/v1/webhooks/psp/" + p }
	var servers []*httptest.Server
	auth := map[string]payments.Authoriser{}
	for _, id := range []string{"a", "b"} {
		p := &fakepsp.Provider{ID: id, APIKey: "k", AdminToken: "admin", WebhookSecret: []byte("whsec-" + id), Redis: env.Redis, RetryBase: 20 * time.Millisecond}
		m := http.NewServeMux()
		p.Routes(m)
		s := httptest.NewServer(m)
		p.PublicURL = s.URL + "/" + id
		r.PSP[id] = p
		servers = append(servers, s)
		hp := &payments.HTTPProvider{ID: id, BaseURL: s.URL, APIKey: "k", Timeout: 2 * time.Second}
		r.Pay.Providers[id], auth[id] = hp, hp
		hooks.Secrets[id] = []byte("whsec-" + id)
		if err := p.SetKnobs(context.Background(), r.Sale.Org, fakepsp.Knobs{OutageMode: "hang"}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range r.PSP {
			p.Wait()
		}
		for _, s := range servers {
			s.Close()
		}
		core.Close()
	})
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	co := env.Svc
	r.Tickets = &tickets.Service{Pool: env.Pool, Snaps: env.Store, Keys: tickets.NewKeyRing(1, priv), Links: co.Links, Redis: env.Redis, Log: env.Log, IdentitySecret: []byte("test-secret")}
	r.Resale = &resale.Service{Pool: env.Pool, Snaps: env.Store, Checkout: co, Tickets: r.Tickets, Caps: env.Gate, Redis: env.Redis, Secret: []byte("test-secret"), Log: env.Log}
	r.Upgrade = &upgrade.Service{Pool: env.Pool, Snaps: env.Store, Checkout: co, Tickets: r.Tickets, Log: env.Log}
	if ret, ok := co.Inv.(checkout.UnitReturner); ok {
		r.Upgrade.Returns = ret
	}
	co.Specials = map[string]checkout.Special{checkout.KindResale: resale.Special{S: r.Resale}, checkout.KindUpgrade: upgrade.Special{S: r.Upgrade}}
	r.Lottery = &lottery.Service{Pool: env.Pool, Snaps: env.Store, Checkout: co, Caps: env.Gate, CodeKey: []byte("code-key"), Secret: []byte("test-secret"), Log: env.Log}
	co.Access = r.Lottery
	r.Waitlist = &waitlist.Service{Pool: env.Pool, Snaps: env.Store, Checkout: co, Resale: r.Resale, Providers: auth, Preferred: "a", Log: env.Log}
	r.Tickets.Extras = func(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, snap *snapshot.Snapshot, it *tickets.Item) {
		r.Resale.Extras(ctx, tx, t, snap, it)
		r.Upgrade.Offers(ctx, tx, t, it)
	}
	r.Tickets.Listed = r.Resale.IsListed
	r.Tickets.Moved = r.Resale.Moved
	return r
}

// Publish makes the next snapshot version live with the rig's policy, paths and prices.
func (r *Rig) Publish(t *testing.T) {
	t.Helper()
	policy, ups, ga := r.Policy, r.Upgrades, r.GAPrice
	r.Sale.Publish(t, func(doc map[string]any) {
		rules := doc["rules"].(map[string]any)
		rules["maxPerAccount"] = 10
		if policy != nil {
			m := map[string]any{"enabled": policy.Enabled, "closesAt": policy.ClosesAt, "feeMinor": policy.FeeMinor}
			if policy.OpensAt != nil {
				m["opensAt"] = *policy.OpensAt
			}
			rules["resale"] = m
		}
		if len(ups) > 0 {
			var list []any
			for _, u := range ups {
				list = append(list, map[string]any{"fromProductId": u.FromProductID, "toProductId": u.ToProductID, "feeMinor": u.FeeMinor})
			}
			rules["upgrades"] = list
		}
		for _, p := range doc["products"].([]any) {
			pm := p.(map[string]any)
			st := pm["priceSteps"].([]any)[0].(map[string]any)
			switch pm["productId"] {
			case salestest.ProductGA:
				fee := ga / 41
				st["faceMinor"], st["fanFeeMinor"], st["allInMinor"], st["organiserNetMinor"] = ga-fee, fee, ga, ga-fee
				pm["instalments"] = map[string]any{"depositMinor": 1000, "depositBps": nil, "monthlyCount": 9, "dayOfMonth": 1, "lastDueBy": "2027-07-08"}
			case salestest.ProductPlus:
				// The "VIP": its own pool only, so an upgrade's stock moves are plain to see.
				pm["poolIds"] = []any{salestest.PoolPlus}
				st["faceMinor"], st["fanFeeMinor"], st["allInMinor"], st["organiserNetMinor"] = int64(VIPAllIn), int64(0), int64(VIPAllIn), int64(VIPAllIn-1375)
			}
		}
	})
}

// Paid holds and pays an order (a test payment through the one success path).
func (r *Rig) Paid(t *testing.T, b checkout.Buyer, items ...checkout.Item) *checkout.Order {
	t.Helper()
	o := r.Sale.Hold(t, b, items...)
	out := r.Complete(t, o.ID)
	if !out.Paid {
		t.Fatalf("pay: %+v", out)
	}
	return out.Order
}

// Complete confirms a payment of the whole order (a succeeded full-plan attempt at provider A).
func (r *Rig) Complete(t *testing.T, orderID string) checkout.Outcome {
	t.Helper()
	return r.CompleteWith(t, orderID, "full", 0)
}

// CompleteWith confirms a payment recorded as a succeeded attempt with this plan and amount (0:
// the order's total), through the one success path.
func (r *Rig) CompleteWith(t *testing.T, orderID, plan string, amount int64) checkout.Outcome {
	t.Helper()
	ref := uuid.NewString()
	r.Exec(t, `insert into sales.payment_attempts (id, organiser_id, purpose, order_id, buyer_id, provider, provider_key, method, plan, amount_minor, currency, state, deadline_at)
		select $1::uuid, organiser_id, 'order', id, buyer_id, 'a', $1::text, 'hosted_card', $3::text, case when $4::bigint > 0 then $4::bigint else greatest(total_minor, 1) end, currency, 'succeeded', now()
		from sales.orders where id = $2`, ref, orderID, plan, amount)
	out, err := r.Env.Svc.Complete(context.Background(), r.Sale.Org, orderID, ref, "test payment", nil)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	return out
}

// Ticket buys one GA (or the product given) for a fresh account and issues it.
func (r *Rig) Ticket(t *testing.T, product ...string) (checkout.Buyer, *tickets.Ticket) {
	t.Helper()
	b := salestest.Buyer()
	p := salestest.ProductGA
	if len(product) > 0 {
		p = product[0]
	}
	o := r.Paid(t, b, checkout.Item{ProductID: p, Qty: 1})
	if _, err := r.Tickets.Issue(context.Background(), r.Sale.Org, o.ID); err != nil {
		t.Fatal(err)
	}
	return b, r.TicketOfOrder(t, o.ID)
}

// TicketOfOrder is the first ticket of an order.
func (r *Rig) TicketOfOrder(t *testing.T, orderID string) *tickets.Ticket {
	t.Helper()
	var out *tickets.Ticket
	err := db.WithTx(context.Background(), r.Env.Pool, db.RoleCore, r.Sale.Org, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(context.Background(), "select id::text from sales.tickets where order_id = $1 order by line_no, unit_no limit 1", orderID).Scan(&id); err != nil {
			return err
		}
		var err error
		out, err = tickets.LoadTx(context.Background(), tx, id, false)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Load reads a ticket again.
func (r *Rig) Load(t *testing.T, id string) *tickets.Ticket {
	t.Helper()
	var out *tickets.Ticket
	err := db.WithTx(context.Background(), r.Env.Pool, db.RoleCore, r.Sale.Org, func(tx pgx.Tx) error {
		var err error
		out, err = tickets.LoadTx(context.Background(), tx, id, false)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Order reads an order.
func (r *Rig) Order(t *testing.T, id string) *checkout.Order {
	t.Helper()
	o, err := r.Env.Svc.GetIn(context.Background(), r.Sale.Org, id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// Holder is a buyer as a ticket holder.
func Holder(b checkout.Buyer) tickets.Holder { return tickets.Holder{ID: b.ID, Kind: b.Kind} }

// Int reads one integer under the organiser's scope.
func (r *Rig) Int(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var n int64
	err := db.WithTx(context.Background(), r.Env.Pool, db.RoleCore, r.Sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), q, args...).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Str reads one text value under the organiser's scope.
func (r *Rig) Str(t *testing.T, q string, args ...any) string {
	t.Helper()
	var s string
	err := db.WithTx(context.Background(), r.Env.Pool, db.RoleCore, r.Sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), q, args...).Scan(&s)
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Exec runs a statement as the migrating owner (a test's setup).
func (r *Rig) Exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := r.Env.Pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// Feed is an event's door feed kinds in order.
func (r *Rig) Feed(t *testing.T, ticketID string) []string {
	t.Helper()
	rows, err := r.Env.Pool.Query(context.Background(), "select kind || coalesce(':' || (data->>'reason'), '') from sales.door_feed where ticket_id = $1 order by seq", ticketID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		out = append(out, k)
	}
	return out
}

// Code is a problem's code (or the error's text).
func Code(err error) string {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// Data is a problem's data field.
func Data(err error, k string) any {
	var p *apperr.Problem
	if errors.As(err, &p) {
		return p.Data[k]
	}
	return nil
}
