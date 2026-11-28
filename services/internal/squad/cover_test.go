package squad_test

import (
	"context"
	"sync"
	"testing"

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
	link := r.links(t, leader, c.Squad.ID)[2]
	cov, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	r.complete(t, cov.OrderID)
	friend := salestest.Buyer()
	// Before the ticket exists the claim says to try again.
	if _, err := r.svc.Claim(context.Background(), friend, link, "c"); code(err) != apperr.SquadIssuing {
		t.Fatalf("claim before issuing: %v", err)
	}
	if _, err := r.tickets.Issue(context.Background(), r.sale.Org, cov.OrderID); err != nil {
		t.Fatal(err)
	}
	tid, _, gen := r.ticketOf(t, cov.OrderID)
	// A guest must sign in; the leader cannot claim their own cover.
	if _, err := r.svc.Claim(context.Background(), salestest.Guest(), link, "c"); code(err) != apperr.SignInRequired {
		t.Fatalf("guest claim: %v", err)
	}
	if _, err := r.svc.Claim(context.Background(), leader, link, "c"); code(err) != apperr.SquadOwnSeat {
		t.Fatalf("leader claim: %v", err)
	}
	v, err := r.svc.Claim(context.Background(), friend, link, "c")
	if err != nil {
		t.Fatal(err)
	}
	if v.Seat.Status != squad.SeatClaimed || !v.Seat.Mine {
		t.Fatalf("after the claim %+v", v.Seat)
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
	if _, err := r.svc.Claim(context.Background(), friend, link, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Claim(context.Background(), salestest.Buyer(), link, "c"); code(err) != apperr.SquadClaimNot {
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
	if st := seatStatus(v, 2); st != squad.SeatJoined {
		t.Fatalf("seat %s", st)
	}
	if errJoin == nil {
		if _, err := r.svc.Cover(context.Background(), leader, c.Squad.ID, 2); code(err) != apperr.SquadSeatTaken {
			t.Fatalf("cover over a live join: %v", err)
		}
	} else if _, err := r.svc.Join(context.Background(), friend, link, "c", "Bo"); code(err) != apperr.SquadSeatTaken {
		t.Fatalf("join over a cover: %v", err)
	}
}
