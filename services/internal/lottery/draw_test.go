package lottery_test

import (
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

func salesItem(n int) checkout.Item { return checkout.Item{ProductID: salestest.ProductGA, Qty: n} }

// Scenario "Draw allocates winners": with more registrations than passes, winners are taken in
// rank order until the passes are allocated, and the seed, which matches the commitment, is
// published with the order; flagged registrations (more than 3 from one client) come last.
// Scenario "Recompute the draw": the published seed and ids run through the published ranking give
// the same order of winners.
func TestDrawAllocatesAndRecomputes(t *testing.T) {
	r := resaletest.New(t, 1000, 100)
	l := open(t, r, 10)
	for i := 0; i < 30; i++ {
		client := fmt.Sprintf("c%d", i)
		if i >= 25 {
			client = "farm" // 5 from one address: the last 2 are flagged
		}
		register(t, r, fan(), l.ID, 1+i%2, client)
	}
	if _, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID); resaletest.Code(err) != lottery.CodeTooEarly {
		t.Fatalf("draw while open: %v", err)
	}
	closeWindow(t, r, l.ID)
	d, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID)
	if err != nil || d.State != "drawn" || d.Seed == nil {
		t.Fatalf("draw: %+v %v", d, err)
	}
	if won := r.Int(t, "select coalesce(sum(qty), 0) from sales.lottery_registrations where lottery_id = $1 and won", l.ID); won != 10 {
		t.Fatalf("passes allocated: %d", won)
	}
	order, err := r.Lottery.Published(bg, l.ID)
	if err != nil || len(order) != 30 {
		t.Fatalf("published order: %d %v", len(order), err)
	}
	seed, _ := hex.DecodeString(*d.Seed)
	if !commits(seed, d.Commitment) {
		t.Fatal("the published seed does not match the commitment")
	}
	// Anyone recomputes the order from the seed and the ids alone.
	ids := make([]lottery.Entry, len(order))
	for i, e := range order {
		ids[i] = lottery.Entry{ID: e.ID, Flagged: e.Flagged}
	}
	again := lottery.Order(seed, ids)
	for i := range order {
		if again[i].ID != order[i].ID || again[i].Rank != order[i].Rank {
			t.Fatalf("recomputed order differs at %d", i)
		}
	}
	// Flagged registrations are last; winners are the first in the order.
	if !order[len(order)-1].Flagged || !order[len(order)-2].Flagged || order[0].Flagged {
		t.Fatalf("flagged not last: %+v", order[len(order)-3:])
	}
	pos := 0
	for _, e := range order {
		pos++
		won := r.Int(t, "select case when won then 1 else 0 end from sales.lottery_registrations where id = $1", e.ID)
		if p := r.Int(t, "select position from sales.lottery_registrations where id = $1", e.ID); p != int64(pos) {
			t.Fatalf("position %d stored as %d", pos, p)
		}
		if pos > 10 && won == 1 && r.Int(t, "select coalesce(sum(qty), 0) from sales.lottery_registrations where lottery_id = $1 and won and position < $2", l.ID, pos) >= 10 {
			t.Fatalf("a winner after the passes ran out at %d", pos)
		}
	}
}

func commits(seed []byte, commitment string) bool {
	return lottery.Rank(nil, "") != "" && len(seed) == 32 && hashHex(seed) == commitment
}

// Scenario "Draw pressed twice": the stored result is shown and nothing is redrawn.
func TestDrawPressedTwice(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 2)
	for i := 0; i < 5; i++ {
		register(t, r, fan(), l.ID, 1, fmt.Sprintf("c%d", i))
	}
	closeWindow(t, r, l.ID)
	first, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := r.Lottery.Published(bg, l.ID)
	second, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID)
	if err != nil || *second.Seed != *first.Seed || *second.DrawnAt != *first.DrawnAt || *second.Winners != *first.Winners {
		t.Fatalf("second press: %+v %v", second, err)
	}
	after, _ := r.Lottery.Published(bg, l.ID)
	for i := range before {
		if before[i] != after[i] {
			t.Fatal("redrawn")
		}
	}
	// Another organiser cannot draw it.
	if _, err := r.Lottery.Draw(bg, "00000000-0000-4000-8000-000000000000", l.ID); resaletest.Code(err) != lottery.CodeNotFound {
		t.Fatalf("another organiser: %v", err)
	}
}

// Draw next gives the tickets of an expired, unused code to the next ranked registrant; ending the
// lottery puts the product back on normal sale.
func TestDrawNextAndEnd(t *testing.T) {
	r := resaletest.New(t, 100, 100)
	l := open(t, r, 1)
	for i := 0; i < 3; i++ {
		register(t, r, fan(), l.ID, 1, fmt.Sprintf("c%d", i))
	}
	closeWindow(t, r, l.ID)
	if _, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, n, err := r.Lottery.DrawNext(bg, r.Sale.Org, l.ID); err != nil || n != 0 {
		t.Fatalf("draw next while the code is valid: %d %v", n, err)
	}
	r.Exec(t, "update sales.lottery_registrations set code_expires_at = now() - interval '1 second' where lottery_id = $1 and won", l.ID)
	_, n, err := r.Lottery.DrawNext(bg, r.Sale.Org, l.ID)
	if err != nil || n != 1 {
		t.Fatalf("draw next: %d %v", n, err)
	}
	if p := r.Int(t, "select position from sales.lottery_registrations where lottery_id = $1 and won and code_expires_at > now()", l.ID); p != 2 {
		t.Fatalf("next winner's position: %d", p)
	}
	if _, err := r.Lottery.End(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Env.Svc.CreateOrder(bg, salestest.Buyer(), r.Sale.Request(salesItem(1)), ""); err != nil {
		t.Fatalf("normal sale after the lottery ended: %v", err)
	}
}

// The draw at the spec's scale: 5,000 registrations (one pass each) for 1,000 passes, in one press.
func TestDrawAtScale(t *testing.T) {
	r := resaletest.New(t, 2000, 100)
	l := open(t, r, 1000)
	r.Exec(t, `insert into sales.lottery_registrations (id, organiser_id, lottery_id, fan_id, email_hash, qty)
		select gen_random_uuid(), $1, $2, 'fan-' || g, 'mail-' || g, 1 from generate_series(1, 5000) g`, r.Sale.Org, l.ID)
	closeWindow(t, r, l.ID)
	start := time.Now()
	d, err := r.Lottery.Draw(bg, r.Sale.Org, l.ID)
	if err != nil || *d.Winners != 1000 {
		t.Fatalf("draw: %+v %v", d, err)
	}
	t.Logf("drew 5,000 registrations in %s", time.Since(start))
	if n := r.Int(t, "select count(*) from sales.lottery_registrations where lottery_id = $1 and position is not null", l.ID); n != 5000 {
		t.Fatalf("ranked: %d", n)
	}
}
