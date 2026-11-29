// Review regression tests (step 8 review, PR #10): caps on claims, the cap-over refund, one live
// squad per leader, the queued window, the handover limit and payments past the deadline.
package squad_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// D-b: without sale moments a claimant at the per-account maximum is refused, and a claimed
// ticket counts for the claimant and no longer for the leader.
func TestReviewClaimChecksTheClaimantsCap(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	if _, err := r.svc.Leave(context.Background(), friend, r.order(t, j.OrderID)); err != nil {
		t.Fatal(err)
	}
	cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, cov.OrderID)
	if _, err := r.tickets.Issue(context.Background(), r.sale.Org, cov.OrderID); err != nil {
		t.Fatal(err)
	}
	own := r.sale.Hold(t, friend, checkout.Item{ProductID: salestest.ProductGA, Qty: 6}) // the maximum is 6
	r.complete(t, own.ID)
	link := r.links(t, leader, c.Squad.ID)[2]
	if _, err := r.svc.Claim(context.Background(), friend, link, "c", ""); code(err) != apperr.CapReached {
		t.Fatalf("a claim above the maximum: %v", err)
	}
	// A friend with room claims (asked and given), and then counts it.
	other := salestest.Buyer()
	if _, err := r.svc.Claim(context.Background(), other, link, "c", "Cy"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Give(context.Background(), leader, c.Squad.ID, 2); err != nil {
		t.Fatal(err)
	}
	snap, _ := r.env.Store.Load(context.Background(), r.sale.Event)
	if n, _ := r.env.Svc.TicketsOf(context.Background(), r.sale.Org, r.sale.Event, other.ID, snap); n != 1 {
		t.Fatalf("claimant counts %d", n)
	}
	// The leader: own seat + seat 3 unpaid; the claimed seat no longer counts.
	if n, _ := r.env.Svc.TicketsOf(context.Background(), r.sale.Org, r.sale.Event, leader.ID, snap); n != 2 {
		t.Fatalf("leader counts %d", n)
	}
}

// D-b: a friend over their cap at payment is refunded, and the seat goes back to the squad for
// another friend instead of releasing its unit.
func TestReviewCapOverRefundReopensTheSeat(t *testing.T) {
	r := newRig(t, 100)
	st := r.env.Open()
	st.QueueOn = false
	st.CapPerPerson, st.CapPerOrder = 2, 2
	sale := r.env.NewSale(t, r.sale, st)
	lead := r.env.Admitted(t, sale, onsaletest.NewFan())
	c, err := r.svc.Create(context.Background(), lead.Buyer, r.request(2, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, c.LeaderOrderID)
	link := r.links(t, lead.Buyer, c.Squad.ID)[2]
	j2 := r.join(t, salestest.Buyer(), link, "Cy")
	o := r.order(t, j2.OrderID)
	// The payer reached the cap meanwhile (two tickets on the record of truth): payment refunds.
	if _, err := r.env.Pool.Exec(context.Background(), `insert into sales.cap_ledger (organiser_id, event_id, identity_hash, order_id, tickets)
		select organiser_id, event_id, split_part(cap_identity, ',', 1), $2::uuid, 2 from sales.orders where id = $1`, o.ID, c.LeaderOrderID); err != nil {
		t.Fatal(err)
	}
	used := r.used(t)
	out := r.complete(t, o.ID)
	if !out.Refund {
		t.Fatalf("not refunded: %+v", out)
	}
	if r.used(t) != used {
		t.Fatalf("the seat's unit was released: used %d, was %d", r.used(t), used)
	}
	lv, err := r.svc.LinkView(context.Background(), salestest.Buyer(), link, "c")
	if err != nil || lv.Seat.Status != squad.SeatOpen || !lv.Seat.CanJoin {
		t.Fatalf("seat after the refund: %+v %v", lv, err)
	}
	if _, err := r.svc.Join(context.Background(), salestest.Buyer(), link, "c", "Di"); err != nil {
		t.Fatalf("another friend cannot take the reopened seat: %v", err)
	}
}

// D-d: one live squad per leader per sale (or event); a queued sale caps the window at 60 minutes.
func TestReviewOneLiveSquadAndQueuedWindow(t *testing.T) {
	r := newRig(t, 100)
	leader, _ := r.active(t, 2)
	if _, err := r.svc.Create(context.Background(), leader, r.request(2, "Ana"), ""); code(err) != apperr.SquadLive {
		t.Fatalf("a second live squad: %v", err)
	}
	r.window = 600
	r.publish(t)
	st := r.env.Open()
	st.QueueOn = true
	sale := r.env.NewSale(t, r.sale, st)
	f := r.env.Admitted(t, sale, onsaletest.NewFan())
	c, err := r.svc.Create(context.Background(), f.Buyer, r.request(2, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Squad.WindowMinutes != squad.QueuedWindowMax {
		t.Fatalf("window %d with a waiting room", c.Squad.WindowMinutes)
	}
}

// D-d: one seat changes hands at most 8 times in 10 minutes.
func TestReviewHandoverLimit(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	limited := false
	for i := 0; i < squad.HandoversPer10Min+1 && !limited; i++ {
		b := salestest.Buyer()
		j, err := r.svc.Join(context.Background(), b, link, "c", "F")
		if code(err) == apperr.RateLimited {
			limited = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.svc.Leave(context.Background(), b, r.order(t, j.OrderID)); code(err) == apperr.RateLimited {
			limited = true
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if !limited {
		t.Fatal("never limited")
	}
}

// corr L4: past the squad deadline a seat takes no new payment, even with its hold still extended.
func TestReviewNoNewPaymentPastTheDeadline(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, leader, c.Squad.ID)[2], "Bo")
	o := r.details(t, j.OrderID)
	if _, err := r.env.Pool.Exec(context.Background(), `update sales.orders set hold_base_expires_at = now() - interval '1 second',
		hold_expires_at = now() + interval '30 seconds' where id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.press(t, friend, r.order(t, o.ID), "key-late-pay-1", ""); code(err) != apperr.HoldExpired {
		t.Fatalf("a payment past the deadline: %v", err)
	}
}

// sec L4: the leader's erasure keeps the cap ledger rows of a covered ticket a friend claimed (they
// count for the friend); the friend's erasure removes them by identity.
func TestReviewErasureKeepsAClaimantsLedgerRows(t *testing.T) {
	r := newRig(t, 100)
	r.tickets.IdentitySecret = []byte("test-secret")
	st := r.env.Open()
	st.QueueOn = false
	sale := r.env.NewSale(t, r.sale, st)
	lead := r.env.Admitted(t, sale, onsaletest.NewFan())
	c, err := r.svc.Create(context.Background(), lead.Buyer, r.request(2, "Ana"), "")
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, c.LeaderOrderID)
	friend := salestest.Buyer()
	j := r.join(t, friend, r.links(t, lead.Buyer, c.Squad.ID)[2], "Bo")
	if _, err := r.svc.Leave(context.Background(), friend, r.order(t, j.OrderID)); err != nil {
		t.Fatal(err)
	}
	cov, err := r.svc.Cover(context.Background(), lead.Buyer, c.Squad.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, cov.OrderID)
	for _, id := range []string{c.LeaderOrderID, cov.OrderID} {
		if _, err := r.tickets.Issue(context.Background(), r.sale.Org, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.svc.Claim(context.Background(), friend, r.links(t, lead.Buyer, c.Squad.ID)[2], "c", ""); err != nil {
		t.Fatal(err)
	}
	rows := func() int {
		var n int
		_ = r.env.Pool.QueryRow(context.Background(), "select count(*) from sales.cap_ledger where order_id = $1", cov.OrderID).Scan(&n)
		return n
	}
	if rows() != 1 {
		t.Fatalf("claimant rows %d", rows())
	}
	if _, err := r.tickets.Erase(context.Background(), tickets.Person{Sub: lead.Buyer.ID}); err != nil {
		t.Fatal(err)
	}
	if rows() != 1 {
		t.Fatal("the leader's erasure removed the claimant's ledger rows")
	}
	if _, err := r.tickets.Erase(context.Background(), tickets.Person{Sub: friend.ID}); err != nil {
		t.Fatal(err)
	}
	if rows() != 0 {
		t.Fatal("the claimant's erasure kept their ledger rows")
	}
}
