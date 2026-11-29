package lottery_test

import (
	"context"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var bg = context.Background()

// fan is a signed-in fan with a verified email.
func fan() checkout.Buyer {
	b := salestest.Buyer()
	b.Email = b.ID[:8] + "@example.test"
	return b
}

// open makes a lottery whose registration is open now (for tickets GA passes, max 2 per person).
func open(t *testing.T, r *resaletest.Rig, tickets int) *lottery.Lottery {
	t.Helper()
	l, err := r.Lottery.Create(bg, r.Sale.Org, r.Sale.Event, "organiser-1", lottery.CreateRequest{ProductID: salestest.ProductGA, Name: "GA lottery",
		OpensAt: time.Now().Add(-time.Hour), ClosesAt: time.Now().Add(7 * 24 * time.Hour), Tickets: tickets, MaxPerPerson: 2})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return l
}

// close ends the registration window (as the migrating owner).
func closeWindow(t *testing.T, r *resaletest.Rig, id string) {
	t.Helper()
	r.Exec(t, "update sales.lottery_moments set opens_at = now() - interval '2 hours', closes_at = now() - interval '1 second' where id = $1", id)
	// The worker seals the list once the window closed (SealDue); the draw needs it.
	if ok, err := r.Lottery.Seal(bg, r.Sale.Org, id); err != nil || !ok {
		t.Fatalf("seal: %v %v", ok, err)
	}
}

func register(t *testing.T, r *resaletest.Rig, b checkout.Buyer, id string, qty int, client string) *lottery.Lottery {
	t.Helper()
	l, err := r.Lottery.Register(bg, b, id, qty, client)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	return l
}
