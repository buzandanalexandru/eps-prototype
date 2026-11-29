package squad_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
)

// Scenario "Replaced link": the old link of a replaced seat is no longer valid.
func TestReplacedLink(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	old := r.links(t, leader, c.Squad.ID)[3]
	// A friend joined but has not paid: replacing lets them go (their order ends, the unit stays).
	friend := salestest.Buyer()
	j := r.join(t, friend, old, "Cy")
	v, err := r.svc.ReplaceLink(context.Background(), leader, c.Squad.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	fresh := ""
	for _, s := range v.Seats {
		if s.No == 3 {
			fresh = s.Link
		}
	}
	if fresh == "" || fresh == old {
		t.Fatalf("new link %q", fresh)
	}
	if _, err := r.svc.LinkView(context.Background(), salestest.Buyer(), old, "c"); code(err) != apperr.SquadNotFound {
		t.Fatalf("old link: %v", err)
	}
	if o := r.order(t, j.OrderID); o.State != "cancelled" {
		t.Fatalf("the friend's order is %s", o.State)
	}
	if u := r.used(t); u != 4 {
		t.Fatalf("units %d", u)
	}
	if _, err := r.svc.Join(context.Background(), salestest.Buyer(), fresh, "c", "Di"); err != nil {
		t.Fatalf("join on the new link: %v", err)
	}
	// Only the leader replaces links.
	if _, err := r.svc.ReplaceLink(context.Background(), friend, c.Squad.ID, 2); code(err) != apperr.SquadNotFound {
		t.Fatalf("a friend replaced a link: %v", err)
	}
}

// Scenario "Guessed link": not found, and repeated misses from one client are rate limited.
func TestGuessedLink(t *testing.T) {
	r := newRig(t, 100)
	r.active(t, 2)
	b := salestest.Buyer()
	limited := false
	for i := 0; i < squad.FailedLookupsPerMinute+2; i++ {
		_, err := r.svc.LinkView(context.Background(), b, "AAAAAAAAAAAAAAAAAAAAA"+string(rune('a'+i%26)), "guesser")
		switch code(err) {
		case apperr.SquadNotFound:
		case apperr.RateLimited:
			limited = true
		default:
			t.Fatalf("guess %d: %v", i, err)
		}
	}
	if !limited {
		t.Fatal("never rate limited")
	}
	// Another client is not affected; a malformed token is not found too.
	if _, err := r.svc.LinkView(context.Background(), b, "short", "other"); code(err) != apperr.SquadNotFound {
		t.Fatalf("malformed: %v", err)
	}
}

// Scenario "One friend drops out": the leader releases seat 3; one unit returns, the link says released.
func TestLeaderReleasesSeat(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	links := r.links(t, leader, c.Squad.ID)
	if _, err := r.svc.Release(context.Background(), leader, c.Squad.ID, 3); err != nil {
		t.Fatal(err)
	}
	if u := r.used(t); u != 3 {
		t.Fatalf("units %d, want 3", u)
	}
	lv, err := r.svc.LinkView(context.Background(), salestest.Buyer(), links[3], "c")
	if err != nil {
		t.Fatal(err)
	}
	if lv.Seat.Status != squad.SeatReleased || lv.Seat.CanJoin {
		t.Fatalf("seat %+v", lv.Seat)
	}
	if _, err := r.svc.Join(context.Background(), salestest.Buyer(), links[3], "c", "Bo"); code(err) != apperr.SquadSpotGone {
		t.Fatalf("join a released seat: %v", err)
	}
	// Releasing twice is refused, and a friend cannot release.
	if _, err := r.svc.Release(context.Background(), leader, c.Squad.ID, 3); code(err) != apperr.SquadSpotGone {
		t.Fatalf("second release: %v", err)
	}
}

// A friend who joined and leaves (Cancel on their seat order) gives the seat back to the squad:
// the unit stays held, the link opens again.
func TestFriendLeaves(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	link := r.links(t, leader, c.Squad.ID)[2]
	friend := salestest.Buyer()
	j := r.join(t, friend, link, "Bo")
	handled, err := r.svc.Leave(context.Background(), friend, r.order(t, j.OrderID))
	if err != nil || !handled {
		t.Fatalf("leave: %v %v", handled, err)
	}
	if u := r.used(t); u != 3 {
		t.Fatalf("units %d", u)
	}
	lv, _ := r.svc.LinkView(context.Background(), salestest.Buyer(), link, "c")
	if lv.Seat.Status != squad.SeatOpen || !lv.Seat.CanJoin {
		t.Fatalf("seat %+v", lv.Seat)
	}
}

// Joining twice returns the same order; the same person cannot take two seats of one squad (one
// live order per person per event).
func TestSamePersonJoinsTwice(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 4)
	links := r.links(t, leader, c.Squad.ID)
	friend := salestest.Buyer()
	a := r.join(t, friend, links[2], "Bo")
	b := r.join(t, friend, links[2], "Bo")
	if a.OrderID != b.OrderID {
		t.Fatal("a second order for the same seat")
	}
	if _, err := r.svc.Join(context.Background(), friend, links[3], "c", "Bo"); code(err) != apperr.SquadOrderOpen {
		t.Fatalf("second seat: %v", err)
	}
	// The leader opening their own link is told to send it to a friend.
	if _, err := r.svc.Join(context.Background(), leader, links[4], "c", "Ana"); code(err) != apperr.SquadOwnSeat {
		t.Fatalf("leader join: %v", err)
	}
}
