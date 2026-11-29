package waitlist_test

import (
	"sync"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/fakepsp"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resaletest"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// R1a: a second allocator (the core's nudge vs the worker's tick) runs while the first has marked
// fan 1 allocating but not yet created the order: the second gives the ticket to fan 2, and fan 1's
// Buy then fails with EPS-RESALE-GONE (which give() turns into an ended place + voided auth).
func TestReviewSecondAllocatorSkipsHead(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	f1, f2 := salestest.Buyer(), salestest.Buyer()
	e1 := join(t, r, f1, "approve")
	join(t, r, f2, "approve")
	l, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000)
	if err != nil {
		t.Fatal(err)
	}
	// What allocator 1's first transaction commits.
	r.Exec(t, "update sales.waitlist_entries set state = 'allocating', listing_id = $2, allocating_at = now() where id = $1", e1.ID, l.ID)
	ok, err := r.Waitlist.Allocate(bg, r.Sale.Org, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("allocator 2 gave: %v; ticket holder is fan2=%v", ok, r.Load(t, ticketID).HolderID == f2.ID)
	// Allocator 1 continues with give(): Buy for fan 1.
	_, err = r.Resale.Buy(bg, checkout.Buyer{ID: f1.ID, Kind: "account"}, resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID, Waitlist: e1.ID})
	t.Logf("allocator 1's Buy for fan 1: code=%s", resaletest.Code(err))
	if r.Load(t, ticketID).HolderID == f2.ID {
		t.Errorf("BUG: second in line got the ticket while the first was being allocated")
	}
}

// R1b: same with only one fan waiting: the second allocator finds nobody and releases the listing
// to the shop, where a direct buyer takes it ahead of the fan being allocated.
func TestReviewSecondAllocatorReleases(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	f1 := salestest.Buyer()
	e1 := join(t, r, f1, "approve")
	l, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000)
	if err != nil {
		t.Fatal(err)
	}
	r.Exec(t, "update sales.waitlist_entries set state = 'allocating', listing_id = $2, allocating_at = now() where id = $1", e1.ID, l.ID)
	if _, err := r.Waitlist.Allocate(bg, r.Sale.Org, l.ID); err != nil {
		t.Fatal(err)
	}
	pending := r.Str(t, "select waitlist_pending::text from sales.resale_listings where id = $1", l.ID)
	_, err = r.Resale.Buy(bg, salestest.Buyer(), resale.BuyRequest{EventID: r.Sale.Event, ListingID: l.ID})
	t.Logf("pending after 2nd allocator: %s; direct buy err: %v", pending, err)
	if err == nil {
		t.Errorf("BUG: listing released to the shop and held by a direct buyer while a waitlist fan was being allocated")
	}
}

// R1c: real concurrency: two Allocate calls at once on one listing with two fans.
func TestReviewConcurrentAllocate(t *testing.T) {
	const rounds = 8
	r := resaletest.New(t, rounds, 100)
	type s struct {
		seller checkout.Buyer
		ticket string
	}
	var ss []s
	for i := 0; i < rounds; i++ {
		b, tk := r.Ticket(t)
		ss = append(ss, s{b, tk.ID})
	}
	bad := 0
	for i := 0; i < rounds; i++ {
		f1, f2 := salestest.Buyer(), salestest.Buyer()
		e1 := join(t, r, f1, "approve")
		e2 := join(t, r, f2, "approve")
		l, err := r.Resale.List(bg, resaletest.Holder(ss[i].seller), ss[i].ticket, 28000)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for k := 0; k < 2; k++ {
			wg.Add(1)
			go func() { defer wg.Done(); _, _ = r.Waitlist.Allocate(bg, r.Sale.Org, l.ID) }()
		}
		wg.Wait()
		s1 := r.Str(t, "select state || ':' || coalesce(reason,'') from sales.waitlist_entries where id = $1", e1.ID)
		s2 := r.Str(t, "select state || ':' || coalesce(reason,'') from sales.waitlist_entries where id = $1", e2.ID)
		t.Logf("round %d: fan1 %s, fan2 %s", i, s1, s2)
		if s1 != "allocated:" || s2 != "waiting:" {
			bad++
		}
		// clear remaining waiters for the next round
		r.Exec(t, "update sales.waitlist_entries set state = 'left' where state in ('waiting','allocating')")
	}
	if bad > 0 {
		t.Errorf("BUG: %d/%d rounds lost a place or skipped the head", bad, rounds)
	}
}

// R2: a provider answering 503 at capture removes the fan and voids their place.
func TestReviewCapture503RemovesFan(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	f1 := salestest.Buyer()
	e1 := join(t, r, f1, "approve")
	p := r.Str(t, "select provider from sales.waitlist_entries where id = $1", e1.ID)
	if err := r.PSP[p].SetKnobs(bg, r.Sale.Org, fakepsp.Knobs{Outage: true, OutageMode: "503"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000); err != nil {
		t.Fatal(err)
	}
	_, _ = r.Waitlist.Tick(bg)
	st := r.Str(t, "select state || ':' || coalesce(reason,'') from sales.waitlist_entries where id = $1", e1.ID)
	t.Logf("fan after a 503 at capture: %s", st)
	if st != "waiting:" && st != "allocating:" {
		t.Errorf("BUG: a transient provider outage ended the fan's place: %s", st)
	}
}

// R3: the organiser switches resale off while a listing is pending: every fan tried loses their place.
func TestReviewResaleOffKillsWaitlist(t *testing.T) {
	r, seller, ticketID := soldOut(t)
	var ids []string
	for i := 0; i < 3; i++ {
		ids = append(ids, join(t, r, salestest.Buyer(), "approve").ID)
	}
	if _, err := r.Resale.List(bg, resaletest.Holder(seller), ticketID, 28000); err != nil {
		t.Fatal(err)
	}
	r.Policy = &resaletestPolicyOff
	r.Publish(t)
	_, _ = r.Waitlist.Tick(bg)
	for _, id := range ids {
		st := r.Str(t, "select state || ':' || coalesce(reason,'') from sales.waitlist_entries where id = $1", id)
		t.Logf("fan %s: %s", id[:8], st)
		if st != "waiting:" {
			t.Errorf("BUG: fan's place ended because resale was switched off: %s", st)
		}
	}
}

// Review 32: three listings of a sold-out product with three fans waiting go to the fans in their
// order, one each, and none reaches the shop.
func TestReviewThreeListingsThreeFans(t *testing.T) {
	r := resaletest.New(t, 3, 100)
	type held struct {
		b  checkout.Buyer
		id string
	}
	var sellers []held
	for i := 0; i < 3; i++ {
		b, tk := r.Ticket(t)
		sellers = append(sellers, held{b, tk.ID})
	}
	var fans []checkout.Buyer
	for i := 0; i < 3; i++ {
		f := salestest.Buyer()
		join(t, r, f, "approve")
		fans = append(fans, f)
	}
	for _, s := range sellers {
		if _, err := r.Resale.List(bg, resaletest.Holder(s.b), s.id, 28000); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := r.Waitlist.Tick(bg); err != nil {
			t.Fatal(err)
		}
	}
	if _, pub, _ := r.Resale.Public(bg, r.Sale.Event); len(pub) != 0 {
		t.Fatalf("on the shop: %v", pub)
	}
	got := map[string]bool{}
	for i, s := range sellers {
		h := r.Load(t, s.id).HolderID
		got[h] = true
		if h == s.b.ID {
			t.Fatalf("listing %d still the seller's", i)
		}
	}
	for i, f := range fans {
		if !got[f.ID] {
			t.Fatalf("fan %d got no ticket", i)
		}
		if e := mine(t, r, f); e.State != "allocated" {
			t.Fatalf("fan %d: %s", i, e.State)
		}
	}
}
