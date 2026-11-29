package webhooks_test

// Package: services/internal/webhooks (copy next to deliver_test.go).
// Repro: a disabled endpoint's backlog of >2000 due pending deliveries fills webhook_due's inner
// LIMIT 2000 window; the join drops them all, so no other organiser's delivery is ever sent.

import (
	"testing"
	"time"
)

func TestReviewDisabledBacklogStarvesEveryOrganiser(t *testing.T) {
	pool, s := setup(t)
	a, b := organiser(t, pool, false), organiser(t, pool, false)
	ra, rb := newReceiver(500), newReceiver(200)
	defer ra.srv.Close()
	defer rb.srv.Close()
	ea, _, err := s.Create(bg, a, ra.srv.URL+"/eps", []string{"order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(bg, b, rb.srv.URL+"/eps", []string{"order.paid"}); err != nil {
		t.Fatal(err)
	}
	// A big on-sale: 2,100 deliveries queued for A's endpoint (superuser insert, as the fan-out would).
	if _, err := pool.Exec(bg, `insert into sales.webhook_deliveries (organiser_id, endpoint_id, event_id, event_type, payload, next_at)
		select $1, $2, gen_random_uuid(), 'order.paid', '{}'::jsonb, now() - interval '1 hour' from generate_series(1, 2100)`, a, ea.ID); err != nil {
		t.Fatal(err)
	}
	// A's endpoint is turned off (by the organiser, or by 20 failures in a row).
	if err := s.SetState(bg, a, ea.ID, false); err != nil {
		t.Fatal(err)
	}
	// B's order is paid later: its delivery is due now.
	if err := s.Handle(bg, paid(b)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	drain(t, s, 5)
	if n := rb.count(); n == 0 {
		t.Fatalf("organiser B's due delivery was never sent (B received %d) while A's disabled endpoint holds 2,100 due deliveries", n)
	}
}
