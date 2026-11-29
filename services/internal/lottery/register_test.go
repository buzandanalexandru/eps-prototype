package lottery_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// A new lottery publishes its seed's commitment (never the seed) while registration is open.
func TestCreatePublishesCommitment(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 10)
	if l.State != "open" || len(l.Commitment) != 64 || l.Seed != nil {
		t.Fatalf("lottery: %+v", l)
	}
	seed := r.Str(t, "select encode(seed, 'hex') from sales.lottery_moments where id = $1", l.ID)
	raw, _ := hex.DecodeString(seed)
	if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != l.Commitment {
		t.Fatal("the commitment is not the seed's SHA-256")
	}
}

// Scenario "Register twice": the second registration is refused and the first one is shown; a
// second account with the same verified email is the same person.
func TestRegisterTwice(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 10)
	b := fan()
	got := register(t, r, b, l.ID, 2, "c1")
	if got.Mine == nil || got.Mine.Qty != 2 {
		t.Fatalf("registration: %+v", got.Mine)
	}
	_, err := r.Lottery.Register(bg, b, l.ID, 1, "c1")
	if resaletest.Code(err) != lottery.CodeRegistered || resaletest.Data(err, "registrationId") != got.Mine.ID || resaletest.Data(err, "qty") != 2 {
		t.Fatalf("second registration: %v %v", err, resaletest.Data(err, "registrationId"))
	}
	sameEmail := salestest.Buyer()
	sameEmail.Email = b.Email
	if _, err := r.Lottery.Register(bg, sameEmail, l.ID, 1, "c2"); resaletest.Code(err) != lottery.CodeRegistered {
		t.Fatalf("same email, other account: %v", err)
	}
	// Without a verified email, or above the maximum per person: refused.
	if _, err := r.Lottery.Register(bg, salestest.Buyer(), l.ID, 1, "c3"); resaletest.Code(err) != lottery.CodeNeedsEmail {
		t.Fatalf("no verified email: %v", err)
	}
	if _, err := r.Lottery.Register(bg, fan(), l.ID, 3, "c3"); resaletest.Code(err) != lottery.CodeInvalid {
		t.Fatalf("above the maximum: %v", err)
	}
}

// Scenario "Window closed": a registration after the window is refused.
func TestRegisterWindowClosed(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 10)
	closeWindow(t, r, l.ID)
	if _, err := r.Lottery.Register(bg, fan(), l.ID, 1, "c1"); resaletest.Code(err) != lottery.CodeClosed {
		t.Fatalf("after the window: %v", err)
	}
}

// A registration counts within the person's cap per person (it is lowered to what they can still
// buy), and the product a lottery holds is not on normal sale.
func TestRegisterCapAndLockedProduct(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b := fan()
	r.Paid(t, b, salesItem(6))
	r.Paid(t, b, salesItem(3))
	l := open(t, r, 10)
	got := register(t, r, b, l.ID, 2, "c1")
	if got.Mine.Qty != 1 {
		t.Fatalf("registration within the cap of 10 after 9 bought: %d", got.Mine.Qty)
	}
	if _, _, err := r.Env.Svc.CreateOrder(bg, salestest.Buyer(), r.Sale.Request(salesItem(1)), ""); resaletest.Code(err) != lottery.CodeCodeRequired {
		t.Fatalf("normal sale of a lottery product: %v", err)
	}
}
