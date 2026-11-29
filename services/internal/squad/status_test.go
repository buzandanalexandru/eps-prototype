package squad_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Scenario "Leader's view of the squad": each seat shows only its state and the display name the
// friend chose; never an email, a payment method, a contact name or another seat's buyer id.
func TestLeadersViewOfTheSquad(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	links := r.links(t, leader, c.Squad.ID)
	friend := salestest.Buyer()
	j := r.join(t, friend, links[2], "Bo")
	o := r.details(t, j.OrderID) // contact details "Ana Pop", ana@example.test
	res, err := r.press(t, friend, o, "key-status-0001", "")
	if err != nil {
		t.Fatal(err)
	}
	pagePost(t, res.ActionURL, "approve")
	r.waitState(t, j.OrderID, "paid")
	v := r.view(t, leader, c.Squad.ID)
	raw, _ := json.Marshal(v)
	for _, secret := range []string{"ana@example.test", "Ana Pop", friend.ID, "hosted_card", j.OrderID} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("the leader's view shows %q: %s", secret, raw)
		}
	}
	if v.Seats[1].DisplayName != "Bo" || v.Seats[1].Status != squad.SeatPaid || v.Seats[1].Link != "" {
		t.Fatalf("seat 2 %+v", v.Seats[1])
	}
	if v.Seats[2].Status != squad.SeatOpen || v.Seats[2].Link == "" {
		t.Fatalf("seat 3 %+v", v.Seats[2])
	}
	// Friends see the leader's name and the paid count, never other friends' names or links.
	for _, who := range []string{"member", "link"} {
		var fv *squad.View
		if who == "member" {
			fv = r.view(t, friend, c.Squad.ID)
		} else {
			fv, err = r.svc.LinkView(context.Background(), salestest.Buyer(), links[3], "c")
			if err != nil {
				t.Fatal(err)
			}
		}
		raw, _ := json.Marshal(fv)
		if fv.LeaderName != "Ana" || fv.Paid != 2 || strings.Contains(string(raw), "\"Bo\"") || strings.Contains(string(raw), links[3]) || strings.Contains(string(raw), "ana@example.test") {
			t.Fatalf("%s view: %s", who, raw)
		}
	}
	// A stranger cannot open the squad by its id.
	if _, err := r.svc.View(context.Background(), salestest.Buyer(), c.Squad.ID); code(err) != apperr.SquadNotFound {
		t.Fatalf("stranger: %v", err)
	}
}

// Erasure (step 7 D-b) scoped to the person: a friend's erasure clears their name on their seat and
// leaves the leader's name and the other friends' seats alone; the leader's clears the leader's.
func TestErasureClearsOnlyThePersonsSquadNames(t *testing.T) {
	r := newRig(t, 100)
	leader, c := r.active(t, 3)
	links := r.links(t, leader, c.Squad.ID)
	bo, cy := salestest.Buyer(), salestest.Buyer()
	jb := r.join(t, bo, links[2], "Bo")
	r.complete(t, jb.OrderID)
	jc := r.join(t, cy, links[3], "Cy")
	r.complete(t, jc.OrderID)
	for _, id := range []string{c.LeaderOrderID, jb.OrderID, jc.OrderID} {
		if _, err := r.tickets.Issue(context.Background(), r.sale.Org, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.tickets.Erase(context.Background(), tickets.Person{Sub: bo.ID}); err != nil {
		t.Fatal(err)
	}
	v := r.view(t, leader, c.Squad.ID)
	if v.LeaderName != "Ana" || v.Seats[1].DisplayName != "" || v.Seats[2].DisplayName != "Cy" {
		t.Fatalf("after the friend's erasure: leader %q, seats %+v", v.LeaderName, v.Seats)
	}
	if _, err := r.tickets.Erase(context.Background(), tickets.Person{Sub: leader.ID}); err != nil {
		t.Fatal(err)
	}
	// The leader is gone: the squad is no longer theirs to open, and their name is cleared.
	cv := r.view(t, cy, c.Squad.ID)
	if cv.LeaderName != "" || cv.Paid != 3 {
		t.Fatalf("after the leader's erasure: %+v", cv)
	}
}
