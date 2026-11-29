package lottery_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// R5: an upgrade to a product a lottery holds needs no access code.
func TestReviewUpgradeBypassesLottery(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	b, tk := r.Ticket(t)
	if _, err := r.Lottery.Create(bg, r.Sale.Org, r.Sale.Event, "organiser-1", lottery.CreateRequest{ProductID: salestest.ProductPlus, Name: "VIP lottery",
		OpensAt: time.Now().Add(-time.Hour), ClosesAt: time.Now().Add(24 * time.Hour), Tickets: 10, MaxPerPerson: 2}); err != nil {
		t.Fatal(err)
	}
	o, err := r.Upgrade.Start(bg, b, tk.ID, salestest.ProductPlus, "en")
	if err == nil {
		out := r.Complete(t, o.ID)
		t.Logf("upgrade paid: %v; ticket product now VIP: %v", out.Paid, r.Load(t, tk.ID).ProductID == salestest.ProductPlus)
		t.Errorf("BUG: upgrade into a lottery-held product without a code")
	}
}

// R6: two lotteries on one product (e.g. one per day): the gate only checks the first, so the
// second's winners cannot buy.
func TestReviewSecondLotteryWinnersLockedOut(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	_ = open(t, r, 5) // first lottery, still open
	l2, b, code := winner(t, r)
	_, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l2, 1, code), "")
	t.Logf("second lottery winner's hold: %v", err)
	if err != nil {
		t.Errorf("BUG: a valid winner of the second lottery is refused")
	}
}
