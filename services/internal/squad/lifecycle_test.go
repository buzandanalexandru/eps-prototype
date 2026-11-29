package squad_test

import (
	"context"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
)

// Scenario "Leader pays first share": active, deadline now plus the window, the leader's ticket issued.
func TestLeaderPaysFirstShare(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.start(t, 4)
	// A friend cannot join a forming squad.
	links := r.links(t, leader, c.Squad.ID)
	if _, err := r.svc.Join(context.Background(), salestest.Buyer(), links[2], "c", "Bo"); code(err) != apperr.SquadForming {
		t.Fatalf("join while forming: %v", err)
	}
	before := time.Now()
	r.complete(t, c.LeaderOrderID)
	v := r.view(t, leader, c.Squad.ID)
	want := before.Add(30 * time.Minute)
	if v.State != squad.Active || v.Deadline.Before(want.Add(-5*time.Second)) || v.Deadline.After(want.Add(5*time.Second)) {
		t.Fatalf("after the leader paid: %s, deadline %s (want about %s)", v.State, v.Deadline, want)
	}
	if v.Paid != 1 || seatStatus(v, 1) != squad.SeatPaid {
		t.Fatalf("paid %d seat 1 %s", v.Paid, seatStatus(v, 1))
	}
	// The seats now hold until the squad deadline.
	j := r.join(t, salestest.Buyer(), links[3], "Cy")
	if o := r.order(t, j.OrderID); !o.HoldExpiresAt.Equal(v.Deadline) {
		t.Fatalf("seat order deadline %s, squad %s", o.HoldExpiresAt, v.Deadline)
	}
	if n, err := r.tickets.Issue(context.Background(), r.sale.Org, c.LeaderOrderID); err != nil || n != 1 {
		t.Fatalf("leader ticket: %d %v", n, err)
	}
	if n := r.events(t, "squad.seat_paid"); n != 1 {
		t.Fatalf("seat_paid %d", n)
	}
	// Settling again changes nothing (idempotent).
	r.settle(t, c.Squad.ID)
	if n := r.events(t, "squad.seat_paid"); n != 1 {
		t.Fatalf("seat_paid after a second settle: %d", n)
	}
}

// Scenario "Leader never pays": the squad expires, all N units return, no link works.
func TestLeaderNeverPays(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.start(t, 4)
	links := r.links(t, leader, c.Squad.ID)
	if u := r.used(t); u != 4 {
		t.Fatalf("used %d", u)
	}
	// The leader's hold expires (the order sweeper), then the squad sweep settles the squad.
	r.sale.SetHoldDeadline(t, c.LeaderOrderID, time.Now().Add(-time.Second))
	if _, err := (&checkout.Sweeper{Svc: r.env.Svc}).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Pool.Exec(context.Background(), "update sales.squads set check_at = now() where id = $1", c.Squad.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := (&squad.Sweeper{Svc: r.svc}).RunOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	if u := r.used(t); u != 0 {
		t.Fatalf("units not back: %d", u)
	}
	v := r.view(t, leader, c.Squad.ID)
	if v.State != squad.Expired {
		t.Fatalf("state %s", v.State)
	}
	lv, err := r.svc.LinkView(context.Background(), salestest.Buyer(), links[2], "c")
	if err != nil {
		t.Fatal(err)
	}
	if lv.Seat.Status != squad.SeatReleased || lv.Seat.CanJoin {
		t.Fatalf("link after expiry %+v", lv.Seat)
	}
	if _, err := r.svc.Join(context.Background(), salestest.Buyer(), links[2], "c", "Bo"); code(err) != apperr.SquadEnded {
		t.Fatalf("join after expiry: %v", err)
	}
	if n := r.events(t, "squad.expired"); n != 1 {
		t.Fatalf("squad.expired %d", n)
	}
}

// Scenario "Squad completes": the last unpaid seat paid writes one seat_paid and one completed.
func TestSquadCompletes(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	links := r.links(t, leader, c.Squad.ID)
	for _, no := range []int{2, 3} {
		j := r.join(t, salestest.Buyer(), links[no], "F")
		r.complete(t, j.OrderID)
	}
	v := r.view(t, leader, c.Squad.ID)
	if v.State != squad.Complete || v.Paid != 3 {
		t.Fatalf("squad %s paid %d", v.State, v.Paid)
	}
	if n := r.events(t, "squad.seat_paid"); n != 3 {
		t.Fatalf("seat_paid %d", n)
	}
	if n := r.events(t, "squad.completed"); n != 1 {
		t.Fatalf("completed %d", n)
	}
	r.settle(t, c.Squad.ID)
	if n := r.events(t, "squad.completed"); n != 1 {
		t.Fatalf("completed twice: %d", n)
	}
	if u := r.used(t); u != 3 {
		t.Fatalf("sold %d", u)
	}
}

// The leader cancels their own order while forming: the squad expires and every unit returns.
func TestLeaderCancelsWhileForming(t *testing.T) {
	r := newRig(t, 100)
	_, c := r.start(t, 3)
	if _, err := r.env.Svc.Cancel(context.Background(), r.order(t, c.LeaderOrderID)); err != nil {
		t.Fatal(err)
	}
	r.settle(t, c.Squad.ID)
	if u := r.used(t); u != 0 {
		t.Fatalf("units: %d", u)
	}
}
