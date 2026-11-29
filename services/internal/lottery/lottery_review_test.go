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

// R6 (review 9): a second live lottery on the same product is refused with a problem (one live
// lottery per product and day); once the first ended, a new one works and its winners buy.
func TestReviewSecondLotteryWinnersLockedOut(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	first := open(t, r, 5)
	if _, err := r.Lottery.Create(bg, r.Sale.Org, r.Sale.Event, "organiser-1", lottery.CreateRequest{ProductID: salestest.ProductGA, Name: "again",
		OpensAt: time.Now().Add(-time.Hour), ClosesAt: time.Now().Add(time.Hour), Tickets: 2, MaxPerPerson: 2}); resaletest.Code(err) != lottery.CodeOverlap {
		t.Fatalf("overlapping lottery: %v", err)
	}
	if _, err := r.Lottery.End(bg, r.Sale.Org, first.ID); err != nil {
		t.Fatal(err)
	}
	l2, b, code := winner(t, r)
	if _, _, err := r.Env.Svc.CreateOrder(bg, b, req(r, l2, 1, code), ""); err != nil {
		t.Errorf("a valid winner of the second lottery is refused: %v", err)
	}
}

// Review 10: one registration per person whatever the spelling of the email.
func TestReviewEmailVariants(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 5)
	a := fan()
	a.Email = "jane.doe@gmail.com"
	register(t, r, a, l.ID, 1, "c1")
	b := fan()
	b.Email = "JaneDoe+lottery@googlemail.com"
	if _, err := r.Lottery.Register(bg, b, l.ID, 1, "c2"); resaletest.Code(err) != lottery.CodeRegistered {
		t.Fatalf("second spelling of one email: %v", err)
	}
}

// Review 11: the fan sees their public entry and, after the draw, their position.
func TestReviewMineEntryAndPosition(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 1)
	b := fan()
	got := register(t, r, b, l.ID, 1, "c1")
	if got.Mine == nil || got.Mine.Entry != lottery.EntryRef(l.ID, b.ID) {
		t.Fatalf("entry: %+v", got.Mine)
	}
	closeWindow(t, r, l.ID)
	if _, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Lottery.Get(bg, l.ID, b); got.Mine.Position == nil || *got.Mine.Position != 1 {
		t.Fatalf("position: %+v", got.Mine)
	}
}
