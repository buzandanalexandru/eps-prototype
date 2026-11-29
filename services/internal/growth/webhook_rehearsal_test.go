package growth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/webhooks"
)

// Step 10 review (HIGH 3): webhooks decide from the order row, not the payload: an order.issued
// event of a rehearsal order (whose payload has no flag) never reaches the organiser's endpoint,
// while a real order's does.
func TestRehearsalOrdersNeverReachWebhooks(t *testing.T) {
	r := newRig(t, 100, 100)
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer srv.Close()
	ws := &webhooks.Service{Pool: r.env.Pool, Key: webhooks.DevKey(), Policy: webhooks.Policy{AllowPrivate: true}, Jitter: func() float64 { return 1 }}
	if _, _, err := ws.Create(bg, r.sale.Org, srv.URL, []string{"order.issued"}); err != nil {
		t.Fatal(err)
	}
	real := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	sim := r.sale.Hold(t, salestest.Buyer(), item(salestest.ProductGA, 1))
	if _, err := r.env.Pool.Exec(bg, "update sales.orders set rehearsal = true where id = $1", sim.ID); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{real.ID, sim.ID} {
		p, _ := json.Marshal(map[string]any{"orderId": o, "ticketIds": []string{}})
		if err := ws.Handle(bg, outbox.Envelope{ID: uuid.NewString(), Type: "order.issued", OrganiserID: r.sale.Org, OccurredAt: time.Now(), Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ws.RunOnce(bg); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("%d deliveries sent, want 1 (the real order's)", hits.Load())
	}
}
