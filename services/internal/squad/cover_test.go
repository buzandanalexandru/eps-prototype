package squad_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

func (r *rig) ticketOf(t *testing.T, orderID string) (id, holder string, gen int) {
	t.Helper()
	err := db.WithTx(context.Background(), r.env.Pool, db.RoleCore, r.sale.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "select id::text, holder_id, generation from sales.tickets where order_id = $1", orderID).Scan(&id, &holder, &gen)
	})
	if err != nil {
		t.Fatal(err)
	}
	return
}

// Scenario "Leader covers the last seat": the leader pays seat 4, holds its ticket, the squad is
// complete.
func TestLeaderCoversTheLastSeat(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	links := r.links(t, leader, c.Squad.ID)
	for _, no := range []int{2, 3} {
		j := r.join(t, salestest.Buyer(), links[no], "F")
		r.complete(t, j.OrderID)
	}
	cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 4)
	if err != nil {
		t.Fatal(err)
	}
	o := r.details(t, cov.OrderID)
	if o.BuyerID != leader.ID || o.TotalMinor != c.Squad.UnitAllInMinor {
		t.Fatalf("cover order %+v", o)
	}
	res, err := r.press(t, leader, o, "key-cover-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, o.ID, checkout.Paid)
	v := r.waitSquad(t, leader, c.Squad.ID, squad.Complete)
	if v.State != squad.Complete || seatStatus(v, 4) != squad.SeatCovered {
		t.Fatalf("squad %s seat 4 %s", v.State, seatStatus(v, 4))
	}
	if _, err := r.tickets.Issue(context.Background(), r.sale.Org, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, holder, _ := r.ticketOf(t, o.ID); holder != leader.ID {
		t.Fatalf("covered ticket held by %s", holder)
	}
}

// Scenario "Friend claims a covered seat": the ticket is reissued to the friend at a new generation,
// leaves the leader, and the friend can name it.
func TestFriendClaimsACoveredSeat(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	old := r.links(t, leader, c.Squad.ID)[2]
	// The friend took the seat, then gave it back; the leader covers it.
	friend := salestest.Buyer()
	j := r.join(t, friend, old, "Bo")
	if _, err := r.svc.Leave(context.Background(), friend, r.order(t, j.OrderID)); err != nil {
		t.Fatal(err)
	}
	cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, cov.OrderID)
	// Review D-c: the cover gave the seat a fresh link that only the leader sees.
	if _, err := r.svc.LinkView(context.Background(), friend, old, "c"); code(err) != apperr.SquadNotFound {
		t.Fatalf("the shared link after a cover: %v", err)
	}
	link := r.links(t, leader, c.Squad.ID)[2]
	// Before the ticket exists the claim says to try again.
	if _, err := r.svc.Claim(context.Background(), friend, link, "c", ""); code(err) != apperr.SquadIssuing {
		t.Fatalf("claim before issuing: %v", err)
	}
	if _, err := r.tickets.Issue(context.Background(), r.sale.Org, cov.OrderID); err != nil {
		t.Fatal(err)
	}
	tid, _, gen := r.ticketOf(t, cov.OrderID)
	// A guest must sign in; the leader cannot claim their own cover.
	if _, err := r.svc.Claim(context.Background(), salestest.Guest(), link, "c", ""); code(err) != apperr.SignInRequired {
		t.Fatalf("guest claim: %v", err)
	}
	if _, err := r.svc.Claim(context.Background(), leader, link, "c", ""); code(err) != apperr.SquadOwnSeat {
		t.Fatalf("leader claim: %v", err)
	}
	// The friend who last took the seat gets it at once.
	cl, err := r.svc.Claim(context.Background(), friend, link, "c", "")
	if err != nil {
		t.Fatal(err)
	}
	if cl.Pending || cl.Squad.Seat.Status != squad.SeatClaimed || !cl.Squad.Seat.Mine || cl.Squad.Seat.OrderID != "" {
		t.Fatalf("after the claim %+v %+v", cl, cl.Squad.Seat)
	}
	_, holder, gen2 := r.ticketOf(t, cov.OrderID)
	if holder != friend.ID || gen2 != gen+1 {
		t.Fatalf("holder %s gen %d (was %d)", holder, gen2, gen)
	}
	trip, err := r.tickets.TripOf(context.Background(), tickets.Holder{ID: leader.ID, Kind: "account"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range trip.Events {
		for _, it := range ev.Items {
			if it.Ticket.ID == tid {
				t.Fatal("the claimed ticket is still in the leader's wallet")
			}
		}
	}
	if _, err := r.tickets.Personalise(context.Background(), tickets.Holder{ID: friend.ID, Kind: "account"}, tid, "Bo Friend"); err != nil {
		t.Fatalf("the friend names it: %v", err)
	}
	// Claiming again is the same answer; someone else cannot claim it.
	if _, err := r.svc.Claim(context.Background(), friend, link, "c", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Claim(context.Background(), salestest.Buyer(), link, "c", "Zed"); code(err) != apperr.SquadClaimNot {
		t.Fatalf("second claimant: %v", err)
	}
	// A later sync of the leader's order (a replayed order.paid) never moves it back.
	if err := r.tickets.SyncOrder(context.Background(), r.sale.Org, cov.OrderID); err != nil {
		t.Fatal(err)
	}
	if _, holder, _ := r.ticketOf(t, cov.OrderID); holder != friend.ID {
		t.Fatalf("after a sync the holder is %s", holder)
	}
}

// Review D-c: someone who did not take the seat asks for a covered ticket; it moves only when the
// leader gives it, and never once it was scanned in at the door.
func TestCoveredTicketNeedsTheLeadersConfirmation(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	for _, no := range []int{2, 3} {
		cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, no)
		if err != nil {
			t.Fatal(err)
		}
		r.complete(t, cov.OrderID)
		if _, err := r.tickets.Issue(context.Background(), r.sale.Org, cov.OrderID); err != nil {
			t.Fatal(err)
		}
	}
	links := r.links(t, leader, c.Squad.ID)
	asker := salestest.Buyer()
	cl, err := r.svc.Claim(context.Background(), asker, links[2], "c", "Dan")
	if err != nil || !cl.Pending || !cl.Squad.Seat.ClaimPending {
		t.Fatalf("ask: %+v %v", cl, err)
	}
	v := r.view(t, leader, c.Squad.ID)
	if v.Seats[1].ClaimRequest != "Dan" || v.Seats[1].Status != squad.SeatCovered {
		t.Fatalf("the leader sees %+v", v.Seats[1])
	}
	if _, err := r.svc.Give(context.Background(), asker, c.Squad.ID, 2); code(err) != apperr.SquadNotFound {
		t.Fatalf("a non-leader gave it: %v", err)
	}
	if _, err := r.svc.Give(context.Background(), leader, c.Squad.ID, 2); err != nil {
		t.Fatal(err)
	}
	for _, st := range r.view(t, leader, c.Squad.ID).Seats {
		if st.No == 2 && st.Status != squad.SeatClaimed {
			t.Fatalf("seat 2 %s", st.Status)
		}
	}
	// Seat 3's ticket is scanned in at the door: no claim moves it any more.
	var tid string
	if err := r.env.Pool.QueryRow(context.Background(), `select t.id::text from sales.tickets t join sales.squad_seats s on s.order_id = t.order_id
		where s.squad_id = $1 and s.seat_no = 3`, c.Squad.ID).Scan(&tid); err != nil {
		t.Fatal(err)
	}
	dev := uuid.NewString()
	if _, err := r.env.Pool.Exec(context.Background(), `insert into sales.door_devices (id, organiser_id, event_id, gate, created_by) values ($1, $2, $3, 'A', 'staff')`, dev, r.sale.Org, r.sale.Event); err != nil {
		t.Fatal(err)
	}
	if _, err := r.env.Pool.Exec(context.Background(), `insert into sales.ticket_scans (organiser_id, id, event_id, ticket_id, generation, device_id, gate, scanned_at, result)
		values ($1, $2, $3, $4, 1, $5, 'A', now(), 'admitted')`, r.sale.Org, uuid.NewString(), r.sale.Event, tid, dev); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Claim(context.Background(), asker, links[3], "c", "Dan"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Give(context.Background(), leader, c.Squad.ID, 3); code(err) != apperr.SquadClaimNot {
		t.Fatalf("a scanned ticket moved: %v", err)
	}
}

// Scenario "Friend pays while the leader covers": only one is charged; the other is refused before
// any charge.
func TestCoverRacesAFriendsPayment(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 2)
	link := r.links(t, leader, c.Squad.ID)[2]
	friend := salestest.Buyer()
	var wg sync.WaitGroup
	var errJoin, errCover error
	wg.Add(2)
	go func() { defer wg.Done(); _, errJoin = r.svc.Join(context.Background(), friend, link, "c", "Bo") }()
	go func() { defer wg.Done(); _, errCover = r.svc.Cover(context.Background(), leader, c.Squad.ID, 2) }()
	wg.Wait()
	if (errJoin == nil) == (errCover == nil) {
		t.Fatalf("join %v, cover %v: exactly one must win", errJoin, errCover)
	}
	loser := errJoin
	if loser == nil {
		loser = errCover
	}
	if code(loser) != apperr.SquadSeatTaken {
		t.Fatalf("loser: %v", loser)
	}
	// The winner's order is the seat's; once it is paying the other is still refused.
	v := r.view(t, leader, c.Squad.ID)
	want := squad.SeatJoined
	if errCover == nil {
		want = squad.SeatCovering // the leader's own cover in progress (review D-e)
	}
	if st := seatStatus(v, 2); st != want {
		t.Fatalf("seat %s, want %s", st, want)
	}
	if errJoin == nil {
		if _, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 2); code(err) != apperr.SquadSeatTaken {
			t.Fatalf("cover over a live join: %v", err)
		}
	} else if _, err := r.svc.Join(context.Background(), friend, link, "c", "Bo"); code(err) != apperr.SquadNotFound {
		t.Fatalf("join over a cover (the cover replaced the shared link): %v", err)
	}
}
