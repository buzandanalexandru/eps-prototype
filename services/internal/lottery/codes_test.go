package lottery_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
)

func hashHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// winner draws a one-pass lottery with one registrant and returns them with their code.
func winner(t *testing.T, r *resaletest.Rig) (*lottery.Lottery, checkout.Buyer, string) {
	t.Helper()
	l := open(t, r, 2)
	b := fan()
	register(t, r, b, l.ID, 2, "c1")
	closeWindow(t, r, l.ID)
	if _, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	got, err := r.Lottery.Get(bg, l.ID, b)
	if err != nil || got.Mine == nil || got.Mine.Won == nil || !*got.Mine.Won || got.Mine.Code == nil || len(*got.Mine.Code) != 20 {
		t.Fatalf("winner's view: %+v %v", got.Mine, err)
	}
	if n := r.Int(t, "select count(*) from sales.lottery_registrations where code_hash = sha256(convert_to($1, 'UTF8'))", *got.Mine.Code); n != 1 {
		t.Fatal("the code is not stored as its hash")
	}
	return got, b, *got.Mine.Code
}

func req(r *resaletest.Rig, l *lottery.Lottery, qty int, code string) checkout.CreateRequest {
	return checkout.CreateRequest{EventID: r.Sale.Event, Version: r.Sale.Version, Items: []checkout.Item{{ProductID: l.ProductID, Qty: qty}}, Locale: "en", AccessCode: code}
}

// Scenario "Winner buys": the code unlocks the product for their quantity in the normal checkout,
// and once paid it cannot be used again.
func TestWinnerBuys(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l, b, code := winner(t, r)
	if _, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l, 3, code), ""); resaletest.Code(err) == "" {
		t.Fatal("more than the quantity won")
	}
	o, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l, 2, code), "")
	if err != nil {
		t.Fatalf("winner's hold: %v", err)
	}
	if out := r.Complete(t, o.ID); !out.Paid {
		t.Fatalf("winner's payment: %+v", out)
	}
	if _, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l, 1, code), ""); resaletest.Code(err) != lottery.CodeCodeInvalid {
		t.Fatalf("code used again: %v", err)
	}
	if got, _ := r.Lottery.Get(bg, l.ID, b); !got.Mine.CodeUsed || got.Mine.Code != nil {
		t.Fatalf("used code still shown: %+v", got.Mine)
	}
}

// A code holds one live order at a time; an order that ends unpaid frees it within the window.
func TestCodeOneLiveOrder(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l, b, code := winner(t, r)
	o, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l, 1, code), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Env.Svc.Cancel(bg, o); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l, 1, code), ""); err != nil {
		t.Fatalf("code after its order was cancelled: %v", err)
	}
}

// Scenario "Code used by another account": refused.
func TestCodeUsedByAnotherAccount(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l, _, code := winner(t, r)
	if _, _, err := r.Env.Svc.CreateOrder(bg, fan(), req(r, l, 1, code), ""); resaletest.Code(err) != lottery.CodeCodeInvalid {
		t.Fatalf("another account: %v", err)
	}
}

// Fans who did not win are told so: their registration shows it, with no code.
func TestNonWinnerIsTold(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 1)
	a, b := fan(), fan()
	register(t, r, a, l.ID, 1, "c1")
	register(t, r, b, l.ID, 1, "c2")
	closeWindow(t, r, l.ID)
	if _, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	losers := 0
	for _, x := range []checkout.Buyer{a, b} {
		got, err := r.Lottery.Get(bg, l.ID, x)
		if err != nil || got.Mine == nil || got.Mine.Won == nil {
			t.Fatalf("view: %+v %v", got, err)
		}
		if !*got.Mine.Won {
			losers++
			if got.Mine.Code != nil {
				t.Fatal("a non-winner has a code")
			}
		}
	}
	if losers != 1 {
		t.Fatalf("losers: %d", losers)
	}
}
