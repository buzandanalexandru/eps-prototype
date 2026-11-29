package simulation

import (
	mrand "math/rand/v2"
	"testing"
	"time"
)

// Promoter hub scenario "Simulated fans through tracked links" (step 10): with refs and a share, that
// share of the real fans (never the bots) carries one of the refs, spread across them; refs are
// validated (at most 5, tracked links' form).
func TestRunFansArriveThroughTrackedLinks(t *testing.T) {
	share := 0.5
	k := Knobs{Fans: 1000, Refs: []string{"anaana1234", "bogdan5678", "carla90123"}, RefShare: &share}.Defaults()
	a := &Assignment{RunID: "00000000-0000-4000-8000-000000000001", OpensAt: time.Now().Add(time.Minute), Knobs: k}
	fans := population(a, time.Now(), mrand.New(mrand.NewPCG(1, 2)))
	per := map[string]int{}
	with := 0
	for _, c := range fans {
		if c.ref != "" {
			if c.bot != "" {
				t.Fatal("a bot carries a ref")
			}
			with++
			per[c.ref]++
		}
	}
	real := k.Fans - int(float64(k.Fans)*(*k.BotShare)+0.5)
	if with < real*4/10 || with > real*6/10 || len(per) != 3 {
		t.Fatalf("%d of %d fans with a ref, per ref %v", with, real, per)
	}
	if p := (Knobs{Refs: []string{"a", "b"}}).Defaults().Validate(DefaultLimits); p == nil {
		t.Fatal("malformed refs accepted")
	}
	if p := (Knobs{Refs: []string{"aaaaaaaa1", "aaaaaaaa2", "aaaaaaaa3", "aaaaaaaa4", "aaaaaaaa5", "aaaaaaaa6"}}).Defaults().Validate(DefaultLimits); p == nil {
		t.Fatal("six refs accepted")
	}
	if p := (Knobs{Refs: []string{"anaana1234"}}).Defaults().Validate(DefaultLimits); p != nil || *(Knobs{Refs: []string{"anaana1234"}}).Defaults().RefShare != 0.5 {
		t.Fatalf("one ref with the default share: %v", p)
	}
}
