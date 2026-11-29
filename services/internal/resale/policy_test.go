package resale_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
)

// Scenario "Resale switched off": no Sell or Transfer action is shown and the API refuses both.
func TestResaleSwitchedOff(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	r.Policy = nil
	r.Publish(t)
	b, tk := r.Ticket(t)
	if it := item(t, r, b, tk.ID); it.Resale != nil {
		t.Fatalf("resale actions shown with resale off: %+v", it.Resale)
	}
	if _, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 20000); resaletest.Code(err) != resale.CodeOff {
		t.Fatalf("list with resale off: %v", err)
	}
	if _, err := r.Resale.CreateTransfer(bg, resaletest.Holder(b), tk.ID, ""); resaletest.Code(err) != resale.CodeOff {
		t.Fatalf("transfer with resale off: %v", err)
	}
}

// Scenario "After the closing time": listing and transfer are refused with the closing time.
func TestAfterClosingTime(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	r.Policy.ClosesAt = "2026-01-01T00:00:00.000Z"
	r.Publish(t)
	b, tk := r.Ticket(t)
	_, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 20000)
	if resaletest.Code(err) != resale.CodeClosed || resaletest.Data(err, "closesAt") != "2026-01-01T00:00:00Z" {
		t.Fatalf("list after close: %v %v", err, resaletest.Data(err, "closesAt"))
	}
	_, err = r.Resale.CreateTransfer(bg, resaletest.Holder(b), tk.ID, "")
	if resaletest.Code(err) != resale.CodeClosed || resaletest.Data(err, "closesAt") == nil {
		t.Fatalf("transfer after close: %v", err)
	}
	if it := item(t, r, b, tk.ID); it.Resale == nil || it.Resale.CanList || it.Resale.Blocked != "closed" {
		t.Fatalf("item after close: %+v", it.Resale)
	}
}

// Resale that opens later is refused until it opens.
func TestBeforeOpening(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	opens := "2027-06-01T00:00:00.000Z"
	r.Policy.OpensAt = &opens
	r.Publish(t)
	b, tk := r.Ticket(t)
	if _, err := r.Resale.List(bg, resaletest.Holder(b), tk.ID, 20000); resaletest.Code(err) != resale.CodeNotOpen {
		t.Fatalf("list before opening: %v", err)
	}
}
