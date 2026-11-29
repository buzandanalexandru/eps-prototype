package resale_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/door"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

func list(t *testing.T, r *resaletest.Rig, b checkout.Buyer, tk *tickets.Ticket, price int64) *resale.Listing {
	t.Helper()
	l, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, price)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return l
}

func buy(t *testing.T, r *resaletest.Rig, b checkout.Buyer, l *resale.Listing) *checkout.Order {
	t.Helper()
	o, err := r.Resale.Buy(bg, b, resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID, Locale: "en"})
	if err != nil {
		t.Fatalf("buy: %v", err)
	}
	return o
}

func item(t *testing.T, r *resaletest.Rig, b checkout.Buyer, ticketID string) *tickets.Item {
	t.Helper()
	e, err := r.Tickets.TicketFor(bg, resaletest.Holder(b), ticketID)
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	return e.Items[0]
}

// doorRig registers a door device for the rig's event (the door is open at any time in tests).
func doorRig(t *testing.T, r *resaletest.Rig) (*door.Service, door.Staff, string) {
	t.Helper()
	d := &door.Service{Pool: r.Env.Pool, Snaps: r.Env.Store, Anytime: true, DeviceKey: []byte("device-key")}
	st := door.Staff{Org: r.Sale.Org, Role: "box_office", Sub: "staff-1"}
	dev, err := d.Register(bg, st, r.Sale.Event, "Gate A")
	if err != nil {
		t.Fatal(err)
	}
	r.Exec(t, "update sales.door_devices set created_at = now() - interval '2 hours' where id = $1", dev.ID)
	return d, st, dev.Token
}

func scan(t *testing.T, d *door.Service, st door.Staff, event, token string, tk *tickets.Ticket, at time.Time) door.ScanResult {
	t.Helper()
	res, err := d.Upload(bg, st, event, token, []door.Scan{{ID: uuid.NewString(), TicketID: tk.ID, Generation: tk.Generation, ScannedAt: at}}, nil)
	if err != nil || len(res) != 1 {
		t.Fatalf("upload: %v %v", res, err)
	}
	return res[0]
}

var _ = salestest.ProductGA

// press is one Pay press of a hosted card at the simulated provider, then the outcome chosen on
// its page (approve, decline_funds, ...).
func press(t *testing.T, r *resaletest.Rig, b checkout.Buyer, o *checkout.Order, outcome string) {
	t.Helper()
	res, err := r.Pay.Pay(bg, b, o, payments.PayRequest{Method: payments.HostedCard, ReturnURL: "https://shop.example.test/s/x/en/checkout?order=" + o.ID}, uuid.NewString())
	if err != nil {
		t.Fatalf("pay: %v", err)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.PostForm(res.ActionURL, url.Values{"outcome": {outcome}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func waitState(t *testing.T, r *resaletest.Rig, orderID string, states ...string) *checkout.Order {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		o := r.Order(t, orderID)
		for _, s := range states {
			if o.State == s {
				return o
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("order %s is %s, want %v", orderID, o.State, states)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
