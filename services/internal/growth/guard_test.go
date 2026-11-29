package growth_test

import (
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
)

// Scenario "Too many wrong codes": 10 wrong codes in the window from one address (or one session)
// refuse every further try from it; right codes are never counted; another client is not affected;
// the window ends it.
func TestCodeGuessingIsLimited(t *testing.T) {
	rdb, err := redisx.Open(testdb.RedisURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	_ = rdb.FlushAll(bg).Err()
	g := &growth.Guard{Redis: rdb, Window: 2 * time.Second}
	for i := 0; i < 9; i++ {
		g.Wrong(bg, "198.51.100.7", "sess-a")
	}
	if !g.Allowed(bg, "198.51.100.7", "sess-a") {
		t.Fatal("refused after 9")
	}
	g.Wrong(bg, "198.51.100.7", "sess-a")
	if g.Allowed(bg, "198.51.100.7", "sess-b") || g.Allowed(bg, "203.0.113.9", "sess-a") {
		t.Fatal("allowed after 10 wrong codes (same address, or same session)")
	}
	if !g.Allowed(bg, "203.0.113.9", "sess-c") {
		t.Fatal("another client refused")
	}
	time.Sleep(2200 * time.Millisecond)
	if !g.Allowed(bg, "198.51.100.7", "sess-a") {
		t.Fatal("still refused after the window")
	}
}
