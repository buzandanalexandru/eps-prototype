package squad_test

import (
	"context"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
)

// Scenario "Two of four paid at the deadline": 2 units return, the squad closes, the paid tickets
// stay valid, links 3 and 4 say the spot has expired.
func TestTwoOfFourAtTheDeadline(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	links := r.links(t, leader, c.Squad.ID)
	j := r.join(t, salestest.Buyer(), links[2], "Bo")
	r.complete(t, j.OrderID)
	r.join(t, salestest.Buyer(), links[3], "Cy") // joined, never paid
	if u := r.used(t); u != 4 {
		t.Fatalf("used %d", u)
	}
	r.pastDeadline(t, c.Squad.ID)
	if n, err := (&squad.Sweeper{Svc: r.svc}).RunOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("sweep %d %v", n, err)
	}
	if u := r.used(t); u != 2 {
		t.Fatalf("used %d, want the 2 paid", u)
	}
	v := r.view(t, leader, c.Squad.ID)
	if v.State != squad.Closed || v.Paid != 2 || seatStatus(v, 3) != squad.SeatReleased || seatStatus(v, 4) != squad.SeatReleased {
		t.Fatalf("squad %s paid %d seats %+v", v.State, v.Paid, v.Seats)
	}
	for _, no := range []int{3, 4} {
		lv, err := r.svc.LinkView(context.Background(), salestest.Buyer(), links[no], "c")
		if err != nil || lv.Seat.Status != squad.SeatReleased || lv.State != squad.Closed {
			t.Fatalf("link %d: %+v %v", no, lv, err)
		}
	}
	if o := r.order(t, j.OrderID); o.State != checkout.Paid {
		t.Fatalf("paid seat %s", o.State)
	}
	if n := r.events(t, "squad.expired"); n != 1 {
		t.Fatalf("squad.expired %d", n)
	}
}

// Scenario "Payment in flight at the deadline": the seat waits for its payment, which then counts.
func TestPaymentInFlightAtTheDeadline(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.details(t, j.OrderID)
	res, err := r.press(t, friend, o, "key-flight-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	r.pastDeadline(t, c.Squad.ID) // the paying order keeps its hold (its attempt is open)
	r.settle(t, c.Squad.ID)
	if _, err := (&checkout.Sweeper{Svc: r.env.Svc}).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := r.view(t, leader, c.Squad.ID); v.State != squad.Active || seatStatus(v, 2) != squad.SeatPaying {
		t.Fatalf("at the deadline: %s seat 2 %s", v.State, seatStatus(v, 2))
	}
	// Confirmed afterwards (40 s in the scenario: within the attempt's limit).
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, j.OrderID, checkout.Paid)
	v := r.waitSquad(t, leader, c.Squad.ID, squad.Complete)
	if v.State != squad.Complete || v.Paid != 2 {
		t.Fatalf("after: %s paid %d", v.State, v.Paid)
	}
	if n, err := r.tickets.Issue(context.Background(), r.sale.Org, j.OrderID); err != nil || n != 1 {
		t.Fatalf("issue %d %v", n, err)
	}
}

// Scenario "Late confirmation after release": refunded (simulated), no ticket, and the friend's page
// says the spot expired and the money was returned.
func TestLateConfirmationRefunded(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	friend := salestest.Buyer()
	j := r.join(t, friend, link, "Bo")
	o := r.details(t, j.OrderID)
	res, err := r.press(t, friend, o, "key-lateref-01", "")
	if err != nil {
		t.Fatal(err)
	}
	// The attempt ran out unresolved (EPS-PAY-TIMEOUT: the order is payment failed) and the
	// deadline passed: the seat is released.
	if _, err := r.env.Pool.Exec(context.Background(), `update sales.payment_attempts set state = 'failed', error_code = 'EPS-PAY-TIMEOUT' where order_id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Pool.Exec(context.Background(), `update sales.orders set state = 'payment_failed' where id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}
	r.pastDeadline(t, c.Squad.ID)
	r.settle(t, c.Squad.ID)
	if got := r.order(t, o.ID).State; got != checkout.Expired {
		t.Fatalf("seat order %s", got)
	}
	used := r.used(t)
	// The provider confirms it now.
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, o.ID, checkout.Refunded)
	if r.used(t) != used {
		t.Fatal("a late payment took stock")
	}
	if n, _ := r.tickets.Issue(context.Background(), r.sale.Org, o.ID); n != 0 {
		t.Fatal("a ticket for a refunded seat")
	}
	waitAttempt(t, r, o.ID, payments.Refunded)
	lv, err := r.svc.LinkView(context.Background(), friend, link, "c")
	if err != nil {
		t.Fatal(err)
	}
	if lv.Seat.Status != squad.SeatReleased || !lv.Seat.Refunded {
		t.Fatalf("friend's page %+v", lv.Seat)
	}
	if got := r.order(t, o.ID).LastErrorCode; got == nil || *got != apperr.SquadSpotGone {
		t.Fatalf("order code %v", got)
	}
}

// Scenario "Worker down at the deadline": the sweep closes the squad when it comes back, and running
// it again (or the order sweeper as well) never releases a unit twice.
func TestWorkerDownAtTheDeadline(t *testing.T) {
	r := newRig(t, 100)
	other := r.sale.Hold(t, salestest.Buyer(), checkout.Item{ProductID: salestest.ProductGA, Qty: 1})
	leader, c := r.active(t, 4)
	_ = leader
	r.pastDeadline(t, c.Squad.ID) // long past: nobody swept
	if u := r.used(t); u != 5 {
		t.Fatalf("used %d", u)
	}
	sw := &squad.Sweeper{Svc: r.svc}
	for i := 0; i < 3; i++ {
		if _, err := sw.RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := (&checkout.Sweeper{Svc: r.env.Svc}).RunOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if u := r.used(t); u != 2 {
		t.Fatalf("used %d, want the leader's seat and the other order", u)
	}
	if r.order(t, other.ID).State != checkout.Held {
		t.Fatal("another buyer's hold was touched")
	}
	if n := r.events(t, "squad.expired"); n != 1 {
		t.Fatalf("squad.expired %d", n)
	}
}

func sleep() { time.Sleep(20 * time.Millisecond) }

func waitAttempt(t *testing.T, r *rig, orderID, state string) {
	t.Helper()
	for i := 0; i < 250; i++ {
		a, err := r.pay.LatestAttempt(context.Background(), r.sale.Org, orderID)
		if err == nil && a != nil && a.State == state {
			return
		}
		sleep()
	}
	a, _ := r.pay.LatestAttempt(context.Background(), r.sale.Org, orderID)
	t.Fatalf("attempt %+v, want %s", a, state)
}
