package webhooks_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
	"github.com/buzandanalexandru/eps-prototype/services/internal/webhooks"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

type got struct {
	id, ts, sig string
	body        []byte
}

// receiver answers with the statuses in turn (the last one repeats) and records every request.
type receiver struct {
	mu       sync.Mutex
	statuses []int
	reqs     []got
	srv      *httptest.Server
}

func newReceiver(statuses ...int) *receiver {
	r := &receiver{statuses: statuses}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, got{req.Header.Get("EPS-Webhook-Id"), req.Header.Get("EPS-Webhook-Timestamp"), req.Header.Get("EPS-Signature"), b})
		st := r.statuses[min(len(r.reqs)-1, len(r.statuses)-1)]
		r.mu.Unlock()
		w.WriteHeader(st)
	}))
	return r
}

func (r *receiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

func setup(t *testing.T) (*pgxpool.Pool, *webhooks.Service) {
	t.Helper()
	pool, _ := testdb.Migrated(t)
	webhooks.Backoff = []time.Duration{0, 0, 0, 0, 0}
	t.Cleanup(func() {
		webhooks.Backoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}
	})
	return pool, &webhooks.Service{Pool: pool, Key: webhooks.DevKey(), Policy: webhooks.Policy{AllowPrivate: true}, Jitter: func() float64 { return 1 }}
}

func organiser(t *testing.T, pool *pgxpool.Pool, sample bool) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := pool.Exec(bg, "insert into control.organisers (id, slug, name, is_sample) values ($1, $2, 'Org', $3)", id, "o"+strings.ReplaceAll(id[:8], "-", ""), sample); err != nil {
		t.Fatal(err)
	}
	return id
}

func paid(org string) outbox.Envelope {
	p, _ := json.Marshal(map[string]any{"orderId": uuid.NewString(), "eventId": uuid.NewString(), "totalMinor": 55248, "currency": "RON", "kind": "sale"})
	return outbox.Envelope{ID: uuid.NewString(), Type: "order.paid", OrganiserID: org, OccurredAt: time.Now(), Payload: p}
}

func drain(t *testing.T, s *webhooks.Service, rounds int) {
	t.Helper()
	for i := 0; i < rounds; i++ {
		if _, err := s.RunOnce(bg); err != nil {
			t.Fatal(err)
		}
	}
}

func deliveries(t *testing.T, s *webhooks.Service, org string) []webhooks.Endpoint {
	t.Helper()
	list, err := s.List(bg, org)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Scenario "Receiver verifies the signature": an order of the organiser is paid; its endpoint gets
// one POST whose signature verifies with its secret (and only once, however often the event is
// delivered to the consumer), and another organiser's endpoint gets nothing.
func TestSignedDeliveryToTheOwnOrganiserOnly(t *testing.T) {
	pool, s := setup(t)
	a, b := organiser(t, pool, false), organiser(t, pool, false)
	ra, rb := newReceiver(200), newReceiver(200)
	defer ra.srv.Close()
	defer rb.srv.Close()
	_, secret, err := s.Create(bg, a, ra.srv.URL+"/eps", []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(bg, b, rb.srv.URL+"/eps", []string{"order.paid"}); err != nil {
		t.Fatal(err)
	}
	e := paid(a)
	for i := 0; i < 3; i++ { // redelivered to the consumer
		if err := s.Handle(bg, e); err != nil {
			t.Fatal(err)
		}
	}
	// A simulated (rehearsal) order never goes out; another type nobody subscribed to neither.
	sim := paid(a)
	sim.Payload, _ = json.Marshal(map[string]any{"orderId": uuid.NewString(), "simulated": true})
	_ = s.Handle(bg, sim)
	exp := paid(a)
	exp.Type = "order.expired"
	_ = s.Handle(bg, exp)
	drain(t, s, 2)
	if ra.count() != 1 || rb.count() != 0 {
		t.Fatalf("A got %d, B got %d", ra.count(), rb.count())
	}
	g := ra.reqs[0]
	if g.id != e.ID || !webhooks.Verify(secret, g.sig, g.ts, g.body, time.Now()) {
		t.Fatalf("signature does not verify: %+v", g)
	}
	if webhooks.Verify(secret, g.sig, g.ts, append(g.body, ' '), time.Now()) || webhooks.Verify("whsec_other", g.sig, g.ts, g.body, time.Now()) {
		t.Fatal("a tampered body or another secret verified")
	}
	// Replay protection: the same signed request is refused once its timestamp is old.
	if webhooks.Verify(secret, g.sig, g.ts, g.body, time.Now().Add(6*time.Minute)) {
		t.Fatal("old timestamp accepted")
	}
	var body webhooks.Body
	if err := json.Unmarshal(g.body, &body); err != nil || body.ID != e.ID || body.OrganiserID != a || body.Type != "order.paid" {
		t.Fatalf("body %s", g.body)
	}
	if strings.Contains(string(g.body), "@") {
		t.Fatal("personal data in the payload")
	}
}

// Scenario "Receiver down, then back": 500 twice and then 200: three attempts with their statuses
// in the log, delivered, one event id.
func TestRetriesUntilDelivered(t *testing.T) {
	pool, s := setup(t)
	a := organiser(t, pool, false)
	r := newReceiver(500, 500, 200)
	defer r.srv.Close()
	if _, _, err := s.Create(bg, a, r.srv.URL, []string{"order.paid"}); err != nil {
		t.Fatal(err)
	}
	e := paid(a)
	_ = s.Handle(bg, e)
	drain(t, s, 5)
	d := deliveries(t, s, a)[0].Deliveries[0]
	if r.count() != 3 || d.State != "delivered" || d.Attempts != 3 || len(d.Log) != 3 || d.Log[0].Status != 500 || d.Log[1].Status != 500 || d.Log[2].Status != 200 {
		t.Fatalf("hits %d delivery %+v", r.count(), d)
	}
	for _, g := range r.reqs {
		if g.id != e.ID {
			t.Fatalf("event id changed: %s", g.id)
		}
	}
	// Redeliver sends it again with the same event id.
	if err := s.Redeliver(bg, a, d.ID); err != nil {
		t.Fatal(err)
	}
	drain(t, s, 1)
	if r.count() != 4 || r.reqs[3].id != e.ID {
		t.Fatalf("redeliver %d", r.count())
	}
}

// After 6 attempts a delivery fails; after 20 failed attempts in a row the endpoint is disabled.
func TestFailsAfterSixAttemptsAndEndpointDisabledAfterTwenty(t *testing.T) {
	pool, s := setup(t)
	a := organiser(t, pool, false)
	r := newReceiver(500)
	defer r.srv.Close()
	if _, _, err := s.Create(bg, a, r.srv.URL, []string{"order.paid"}); err != nil {
		t.Fatal(err)
	}
	_ = s.Handle(bg, paid(a))
	drain(t, s, 8)
	ep := deliveries(t, s, a)[0]
	if r.count() != 6 || ep.Deliveries[0].State != "failed" || ep.Deliveries[0].Attempts != 6 {
		t.Fatalf("hits %d %+v", r.count(), ep.Deliveries[0])
	}
	for i := 0; i < 3; i++ {
		_ = s.Handle(bg, paid(a))
	}
	drain(t, s, 30)
	ep = deliveries(t, s, a)[0]
	if ep.State != "disabled" || r.count() != 20 {
		t.Fatalf("state %s after %d attempts", ep.State, r.count())
	}
}

// A rotated secret: for 24 hours deliveries carry both signatures, so a receiver with either
// secret verifies.
func TestRotatedSecretSignsWithBoth(t *testing.T) {
	pool, s := setup(t)
	a := organiser(t, pool, false)
	r := newReceiver(200)
	defer r.srv.Close()
	ep, old, err := s.Create(bg, a, r.srv.URL, []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Rotate(bg, a, ep.ID)
	if err != nil || fresh == old {
		t.Fatal(err)
	}
	_ = s.Handle(bg, paid(a))
	drain(t, s, 1)
	g := r.reqs[0]
	if strings.Count(g.sig, "v1=") != 2 || !webhooks.Verify(old, g.sig, g.ts, g.body, time.Now()) || !webhooks.Verify(fresh, g.sig, g.ts, g.body, time.Now()) {
		t.Fatalf("signatures %q", g.sig)
	}
	// Another organiser cannot rotate, test or delete it.
	b := organiser(t, pool, false)
	if _, err := s.Rotate(bg, b, ep.ID); err == nil {
		t.Fatal("rotated by another organiser")
	}
	if _, err := s.Test(bg, b, ep.ID); err == nil {
		t.Fatal("tested by another organiser")
	}
}

// A slow receiver: an attempt gives up after 5 seconds and is retried later.
func TestSlowReceiverTimesOut(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	pool, s := setup(t)
	a := organiser(t, pool, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(6 * time.Second) }))
	defer srv.Close()
	if _, _, err := s.Create(bg, a, srv.URL, []string{"order.paid"}); err != nil {
		t.Fatal(err)
	}
	_ = s.Handle(bg, paid(a))
	start := time.Now()
	drain(t, s, 1)
	if d := time.Since(start); d > 6*time.Second {
		t.Fatalf("attempt took %v", d)
	}
	d := deliveries(t, s, a)[0].Deliveries[0]
	if d.State != "pending" || d.Attempts != 1 || d.LastError == nil || !strings.Contains(*d.LastError, "timed out") {
		t.Fatalf("delivery %+v", d)
	}
}

// Scenario "Send a test event": the sample organiser's endpoint pointed at the demo receiver gets a
// test.ping that the receiver verifies; a tampered one is refused, and another organiser's
// receiver path answers nothing.
func TestDemoReceiverVerifiesTestEvent(t *testing.T) {
	pool, s := setup(t)
	a := organiser(t, pool, true)
	path := "/v1/public/webhook-sink/" + a
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ok, err := s.Sink(r.Context(), a, path, r.Header, b)
		if err != nil || !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()
	ep, _, err := s.Create(bg, a, sink.URL+path, []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(bg, a, ep.ID); err != nil {
		t.Fatal(err)
	}
	drain(t, s, 1)
	got := deliveries(t, s, a)[0]
	if got.Deliveries[0].EventType != webhooks.TestType || got.Deliveries[0].State != "delivered" || len(got.Sink) != 1 || !got.Sink[0].Verified {
		t.Fatalf("test delivery %+v sink %+v", got.Deliveries[0], got.Sink)
	}
	// A forged delivery to the receiver does not verify.
	body := []byte(`{"id":"` + uuid.NewString() + `","type":"test.ping","organiser_id":"` + a + `"}`)
	h := http.Header{}
	var in webhooks.Body
	_ = json.Unmarshal(body, &in)
	h.Set("EPS-Webhook-Id", in.ID)
	h.Set("EPS-Webhook-Timestamp", "1")
	h.Set("EPS-Signature", "v1=00")
	if ok, _ := s.Sink(bg, a, path, h, body); ok {
		t.Fatal("forged delivery verified")
	}
	// Not a sample organiser: nothing.
	b := organiser(t, pool, false)
	if ok, _ := s.Sink(bg, b, "/v1/public/webhook-sink/"+b, h, body); ok {
		t.Fatal("non-sample organiser's receiver answered")
	}
	_ = db.WithTx(bg, pool, db.RoleCore, a, func(tx pgx.Tx) error { return nil })
}

// Step 10 review (HIGH 1, LOW 19): a disabled endpoint's waiting deliveries are parked and come back
// due when it is turned on; tests are limited per endpoint; a second rotation inside the 24-hour
// overlap is refused; a secret sealed for one endpoint does not open for another (AAD).
func TestParkingLimitsAndRotationOverlap(t *testing.T) {
	pool, s := setup(t)
	a := organiser(t, pool, false)
	r := newReceiver(200)
	defer r.srv.Close()
	ep, _, err := s.Create(bg, a, r.srv.URL, []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(bg, a, ep.ID, false); err != nil {
		t.Fatal(err)
	}
	// Queued while off? No: the fan-out skips an organiser without an active endpoint.
	_ = s.Handle(bg, paid(a))
	if err := s.SetState(bg, a, ep.ID, true); err != nil {
		t.Fatal(err)
	}
	_ = s.Handle(bg, paid(a))
	if err := s.SetState(bg, a, ep.ID, false); err != nil {
		t.Fatal(err)
	}
	drain(t, s, 2)
	if r.count() != 0 {
		t.Fatal("a parked delivery was sent")
	}
	if err := s.SetState(bg, a, ep.ID, true); err != nil {
		t.Fatal(err)
	}
	drain(t, s, 2)
	if r.count() != 1 {
		t.Fatalf("restored deliveries sent %d, want 1", r.count())
	}
	for i := 0; i < webhooks.TestsPerMinute; i++ {
		if _, err := s.Test(bg, a, ep.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Test(bg, a, ep.ID); err == nil {
		t.Fatal("a sixth test in a minute was accepted")
	}
	if _, err := s.Rotate(bg, a, ep.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rotate(bg, a, ep.ID); err == nil {
		t.Fatal("a second rotation inside the overlap was accepted")
	}
	// The sealed secret is bound to its endpoint: copied onto another, it does not open.
	ep2, _, err := s.Create(bg, a, r.srv.URL+"/2", []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(bg, "update sales.webhook_endpoints set secret_ct = (select secret_ct from sales.webhook_endpoints where id = $1) where id = $2", ep.ID, ep2.ID); err != nil {
		t.Fatal(err)
	}
	drain(t, s, 3) // the test pings
	before := r.count()
	_ = s.Handle(bg, paid(a))
	drain(t, s, 2)
	if r.count() != before+1 { // only the original endpoint can sign
		t.Fatalf("sent %d, want %d", r.count()-before, 1)
	}
}
