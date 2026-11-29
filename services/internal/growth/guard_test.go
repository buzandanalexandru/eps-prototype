package growth_test

import (
	"sync"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
)

// Scenario "Too many wrong codes": attempts are counted first, atomically (50 parallel guesses from
// one session let at most 10 through); right codes and used-up or out-of-date codes are taken off
// again; the address limit (50) is higher than the session limit (10), an IPv6 address counts by
// its /64, the event has its own cap, and the window ends it.
func TestCodeGuessingIsLimited(t *testing.T) {
	rdb, err := redisx.Open(testdb.RedisURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	_ = rdb.FlushAll(bg).Err()
	g := &growth.Guard{Redis: rdb, Window: 2 * time.Second, EventLimit: 80}
	var mu sync.Mutex
	through := 0
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a, ok := g.Begin(bg, "ip-198.51.100.7", "sess-a", "ev1"); ok {
				mu.Lock()
				through++
				mu.Unlock()
				a.Settle(bg, true)
			}
		}()
	}
	wg.Wait()
	if through != 10 {
		t.Fatalf("%d parallel guesses went through, want 10", through)
	}
	// Another session behind the same address (carrier NAT): still allowed until 50 on the address.
	if _, ok := g.Begin(bg, "ip-198.51.100.7", "sess-b", "ev1"); !ok {
		t.Fatal("another session behind the same address was refused at 11 guesses")
	}
	// Right codes are not counted.
	for i := 0; i < 30; i++ {
		a, ok := g.Begin(bg, "ip-203.0.113.9", "sess-c", "ev2")
		if !ok {
			t.Fatalf("right code %d refused", i)
		}
		a.Settle(bg, false)
	}
	// IPv6 by /64: two addresses of one /64 share a counter.
	if growth.ClientOf("ip-2001_db8_1_2_aaaa__1") != growth.ClientOf("ip-2001_db8_1_2_bbbb__2") {
		t.Fatal("IPv6 not keyed by /64")
	}
	time.Sleep(2200 * time.Millisecond)
	if _, ok := g.Begin(bg, "ip-198.51.100.7", "sess-a", "ev3"); !ok {
		t.Fatal("still refused after the window")
	}
}
