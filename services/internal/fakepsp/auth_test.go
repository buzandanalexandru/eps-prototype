package fakepsp_test

import (
	"context"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
)

func authClient(r *rig) *payments.HTTPProvider {
	return &payments.HTTPProvider{ID: "a", BaseURL: r.srv.URL, APIKey: "api-key", Timeout: 2 * time.Second}
}

func authReq(key, outcome string) payments.AuthRequest {
	return payments.AuthRequest{Merchant: "m1", AmountMinor: 30000, Currency: "RON", IdempotencyKey: key, Outcome: outcome, ExpiresInSecs: 3600}
}

// Authorise holds an amount without taking it (idempotent by key); a declined card authorises
// nothing.
func TestAuthorise(t *testing.T) {
	r := newRig(t, true)
	c := authClient(r)
	ctx := context.Background()
	a, err := c.Authorise(ctx, authReq("wl-key-0001", "approve"))
	if err != nil || a.Status != "authorised" || a.AmountMinor != 30000 || a.CapturedMinor != 0 {
		t.Fatalf("authorise: %+v %v", a, err)
	}
	again, err := c.Authorise(ctx, authReq("wl-key-0001", "approve"))
	if err != nil || again.ID != a.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	d, err := c.Authorise(ctx, authReq("wl-key-0002", "decline"))
	if err != nil || d.Status != "declined" {
		t.Fatalf("declined: %+v %v", d, err)
	}
	if _, err := c.Capture(ctx, d.ID, 100, "cap-key-0002"); err == nil {
		t.Fatal("captured a declined authorisation")
	}
}

// Capture takes at most the authorised amount, once (a repeat with the same key returns it);
// a card that fails at capture is refused; an expired authorisation cannot be captured.
func TestCapture(t *testing.T) {
	r := newRig(t, true)
	c := authClient(r)
	ctx := context.Background()
	a, _ := c.Authorise(ctx, authReq("wl-key-0003", "approve"))
	if _, err := c.Capture(ctx, a.ID, 30001, "cap-key-0003"); err == nil {
		t.Fatal("captured above the authorised amount")
	}
	got, err := c.Capture(ctx, a.ID, 28000, "cap-key-0003")
	if err != nil || got.Status != "captured" || got.CapturedMinor != 28000 {
		t.Fatalf("capture: %+v %v", got, err)
	}
	if again, err := c.Capture(ctx, a.ID, 28000, "cap-key-0003"); err != nil || again.CapturedMinor != 28000 {
		t.Fatalf("repeat capture: %+v %v", again, err)
	}
	if _, err := c.Capture(ctx, a.ID, 1000, "cap-key-other"); err == nil {
		t.Fatal("second capture with another key")
	}
	if ref, err := c.RefundCapture(ctx, a.ID); err != nil || ref.Status != "refunded" {
		t.Fatalf("refund: %+v %v", ref, err)
	}
	f, _ := c.Authorise(ctx, authReq("wl-key-0004", "capture_fails"))
	if f.Status != "authorised" {
		t.Fatalf("capture_fails authorises first: %+v", f)
	}
	if _, err := c.Capture(ctx, f.ID, 28000, "cap-key-0004"); err == nil {
		t.Fatal("capture of a card that fails at capture")
	}
	short := authReq("wl-key-0005", "approve")
	short.ExpiresInSecs = 60
	e, _ := c.Authorise(ctx, short)
	r.p.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if g, _ := c.GetAuthorisation(ctx, e.ID); g.Status != "expired" {
		t.Fatalf("after its life: %+v", g)
	}
	if _, err := c.Capture(ctx, e.ID, 100, "cap-key-0005"); err == nil {
		t.Fatal("captured an expired authorisation")
	}
}

// Void releases an authorisation (idempotent); a captured one cannot be voided.
func TestVoid(t *testing.T) {
	r := newRig(t, true)
	c := authClient(r)
	ctx := context.Background()
	a, _ := c.Authorise(ctx, authReq("wl-key-0006", "approve"))
	if v, err := c.Void(ctx, a.ID); err != nil || v.Status != "voided" {
		t.Fatalf("void: %+v %v", v, err)
	}
	if v, err := c.Void(ctx, a.ID); err != nil || v.Status != "voided" {
		t.Fatalf("void again: %+v %v", v, err)
	}
	if _, err := c.Capture(ctx, a.ID, 100, "cap-key-0006"); err == nil {
		t.Fatal("captured a voided authorisation")
	}
	b, _ := c.Authorise(ctx, authReq("wl-key-0007", "approve"))
	if _, err := c.Capture(ctx, b.ID, 100, "cap-key-0007"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Void(ctx, b.ID); err == nil {
		t.Fatal("voided a captured authorisation")
	}
}
