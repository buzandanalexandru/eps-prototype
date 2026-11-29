package waitlist_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

// Joining a sold-out product's waitlist: the fan is on the list with their position, and the
// pre-authorisation is held at the provider, not captured (the manual preview check covers the
// screen).
func TestJoinSoldOutProduct(t *testing.T) {
	r, _, _ := soldOut(t)
	a, b := salestest.Buyer(), salestest.Buyer()
	ea := join(t, r, a, "approve")
	eb := join(t, r, b, "")
	if ea.State != "waiting" || ea.Position != 1 || eb.Position != 2 || ea.AuthorisedMinor != resaletest.GAAllIn {
		t.Fatalf("entries: %+v %+v", ea, eb)
	}
	if st, cap := authStatus(t, r, ea.ID); st != "authorised" || cap != 0 {
		t.Fatalf("pre-authorisation: %s %d", st, cap)
	}
	// Joining again returns the same place.
	if again := join(t, r, a, "approve"); again.ID != ea.ID || again.Position != 1 {
		t.Fatalf("second join: %+v", again)
	}
}

// A product that is not sold out has no waitlist, and a guest is asked to sign in.
func TestJoinNeedsSoldOutAndAccount(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	if _, err := r.Waitlist.Join(bg, salestest.Buyer(), waitlist.JoinRequest{EventID: r.Sale.Event, ProductID: salestest.ProductGA}); resaletest.Code(err) != waitlist.CodeNotSoldOut {
		t.Fatalf("not sold out: %v", err)
	}
	if _, err := r.Waitlist.Join(bg, salestest.Guest(), waitlist.JoinRequest{EventID: r.Sale.Event, ProductID: salestest.ProductGA}); resaletest.Code(err) != "EPS-SIGN-IN" {
		t.Fatalf("guest: %v", err)
	}
}

// Scenario "Authorisation refused": the fan is not added and is asked to try another method.
func TestAuthorisationRefused(t *testing.T) {
	r, _, _ := soldOut(t)
	b := salestest.Buyer()
	if _, err := r.Waitlist.Join(bg, b, waitlist.JoinRequest{EventID: r.Sale.Event, ProductID: salestest.ProductGA, Outcome: "decline"}); resaletest.Code(err) != waitlist.CodeDeclined {
		t.Fatalf("declined: %v", err)
	}
	if e := mine(t, r, b); e != nil {
		t.Fatalf("added after a refusal: %+v", e)
	}
	if n := r.Int(t, "select count(*) from sales.waitlist_entries"); n != 0 {
		t.Fatalf("entries: %d", n)
	}
}

// Scenario "Fan leaves": removed, the authorisation voided, everyone behind moves up one place.
func TestFanLeaves(t *testing.T) {
	r, _, _ := soldOut(t)
	a, b, c := salestest.Buyer(), salestest.Buyer(), salestest.Buyer()
	ea := join(t, r, a, "approve")
	join(t, r, b, "approve")
	join(t, r, c, "approve")
	left, err := r.Waitlist.Leave(bg, a, r.Sale.Event, ea.ID)
	if err != nil || left.State != "left" {
		t.Fatalf("leave: %+v %v", left, err)
	}
	if st, _ := authStatus(t, r, ea.ID); st != "voided" {
		t.Fatalf("authorisation after leaving: %s", st)
	}
	if pb, pc := mine(t, r, b).Position, mine(t, r, c).Position; pb != 1 || pc != 2 {
		t.Fatalf("positions after a leave: %d %d", pb, pc)
	}
	if _, err := r.Waitlist.Leave(bg, b, r.Sale.Event, ea.ID); resaletest.Code(err) != waitlist.CodeNotFound {
		t.Fatalf("leave someone else's place: %v", err)
	}
}
