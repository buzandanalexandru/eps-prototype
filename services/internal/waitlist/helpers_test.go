package waitlist_test

import (
	"context"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

// soldOut is a rig whose GA is sold out: the Arena pool holds one unit, sold to the seller.
func soldOut(t *testing.T) (*resaletest.Rig, checkout.Buyer, string) {
	t.Helper()
	r := resaletest.New(t, 1, 100)
	seller, tk := r.Ticket(t)
	return r, seller, tk.ID
}

func join(t *testing.T, r *resaletest.Rig, b checkout.Buyer, outcome string) *waitlist.Entry {
	t.Helper()
	e, err := r.Waitlist.Join(bg, b, waitlist.JoinRequest{EventID: r.Sale.Event, ProductID: salestest.ProductGA, Outcome: outcome})
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	return e
}

func mine(t *testing.T, r *resaletest.Rig, b checkout.Buyer) *waitlist.Entry {
	t.Helper()
	e, err := r.Waitlist.Mine(bg, b, r.Sale.Event, salestest.ProductGA, "")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func authStatus(t *testing.T, r *resaletest.Rig, entryID string) (string, int64) {
	t.Helper()
	p := r.Str(t, "select provider from sales.waitlist_entries where id = $1", entryID)
	id := r.Str(t, "select auth_id from sales.waitlist_entries where id = $1", entryID)
	a, err := r.Waitlist.Providers[p].GetAuthorisation(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return a.Status, a.CapturedMinor
}
