package outbox_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
)

// Scenario "Consumer deduplicates": the same event id twice is applied once.
func TestConsumerAppliesAnIDOnce(t *testing.T) {
	_, rdb := setup(t)
	ctx := context.Background()
	n := 0
	c := &outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "issuer", Name: "w1", Handle: func(context.Context, outbox.Envelope) error { n++; return nil }}
	e := outbox.Envelope{ID: "0c6f8f0e-1111-4111-8111-000000000001", Type: "order.paid", OrganiserID: orgA, OccurredAt: time.Now()}
	for i := 0; i < 2; i++ {
		if _, err := c.Apply(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatalf("applied %d times", n)
	}
}

// Scenario "Other organiser": organiser B never sees A's events, through the API read or a
// consumer limited to B.
func TestEventsStayWithinTheirOrganiser(t *testing.T) {
	pool, rdb := setup(t)
	ctx := context.Background()
	writeN(t, ctx, pool, orgA, 2)
	got, err := outbox.List(ctx, pool, orgB, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("organiser B read %d of A's events", len(got))
	}
	mine, _ := outbox.List(ctx, pool, orgA, 100)
	if len(mine) != 2 {
		t.Fatalf("organiser A read %d of its own events", len(mine))
	}
	if _, err := (&outbox.Relay{Pool: pool, Redis: rdb}).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	seen := 0
	c := &outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "webhooks-b", Name: "w", Organiser: orgB, Handle: func(context.Context, outbox.Envelope) error { seen++; return nil }}
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadOnce(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Fatalf("B's consumer handled %d of A's events", seen)
	}
}

// Step 10 review (HIGH 2): an entry whose handler keeps failing goes to the dead-letter stream after
// its tries and is acknowledged, so the entries after it are handled; a permanent error goes at once.
// A batch handler applies a read at once.
func TestFailingEntryIsDeadLetteredAndBatchApplies(t *testing.T) {
	pool, rdb := setup(t)
	ctx := context.Background()
	writeN(t, ctx, pool, orgA, 3)
	if _, err := (&outbox.Relay{Pool: pool, Redis: rdb}).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var good int
	first := ""
	c := &outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "dl", Name: "w", MaxDeliveries: 3, Handle: func(_ context.Context, e outbox.Envelope) error {
		if first == "" {
			first = e.ID
		}
		if e.ID == first {
			return errors.New("always fails")
		}
		good++
		return nil
	}}
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := c.ReadOnce(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	if good != 2 {
		t.Fatalf("handled %d of the 2 good entries", good)
	}
	if n, _ := rdb.XLen(ctx, outbox.DeadStreamKey(outbox.TopicOrders, "dl")).Result(); n != 1 {
		t.Fatalf("dead-letter stream holds %d", n)
	}
	if p, _ := rdb.XPending(ctx, outbox.StreamKey(outbox.TopicOrders), "dl").Result(); p.Count != 0 {
		t.Fatalf("%d entries still pending", p.Count)
	}
	// A permanent error is dead-lettered at once; a batch handler sees the read at once.
	batches := 0
	b := &outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "batch", Name: "w",
		Handle: func(context.Context, outbox.Envelope) error { return fmt.Errorf("x: %w", outbox.ErrPermanent) },
		Batch:  func(_ context.Context, es []outbox.Envelope) error { batches++; return nil }}
	if err := b.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := b.ReadOnce(ctx, 100); err != nil || n != 3 || batches != 1 {
		t.Fatalf("batch: handled %d in %d batches (%v)", n, batches, err)
	}
}
