package growth

import (
	"context"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
)

// Guard limits code guessing (promoter-hub spec; step 10 review). Every code attempt (a cart check
// or a hold with a code) is counted first, atomically, per browser session, per client address
// (IPv6 by its /64) and per event; an attempt over any limit is refused before the code is looked
// up. Once the code is answered, an attempt that was not a guess (a right code, or one used up or
// outside its dates) is taken off the counters again, so only unknown, disabled or malformed codes
// stay counted for the 10-minute window. The address limit is higher than the session limit, so
// fans behind one carrier-grade NAT address are not locked out by one guesser.
type Guard struct {
	Redis  *redis.Client
	Log    *slog.Logger
	Window time.Duration
	// Limits per window (defaults: 10 per session, 50 per address, 5,000 per event).
	SessionLimit, ClientLimit, EventLimit int64
}

var codesRateLimited = metrics.NewCounter("eps_promo_codes_rate_limited_total", "Code checks and holds refused for too many wrong codes.")

func (g *Guard) window() time.Duration {
	if g.Window > 0 {
		return g.Window
	}
	return 10 * time.Minute
}

func or(v, d int64) int64 {
	if v > 0 {
		return v
	}
	return d
}

// ClientOf is a client key with an IPv6 address cut to its /64 (one household or phone network).
func ClientOf(key string) string {
	for _, p := range []string{"ip-", "conn-", "sim-"} {
		if rest, ok := strings.CutPrefix(key, p); ok {
			if a, err := netip.ParseAddr(strings.ReplaceAll(rest, "_", ":")); err == nil && a.Is6() && !a.Is4In6() {
				pfx, _ := a.Prefix(64)
				return p + strings.ReplaceAll(pfx.String(), ":", "_")
			}
		}
	}
	return key
}

// Attempt is one counted code attempt.
type Attempt struct {
	g    *Guard
	keys []string
}

var attemptScript = redis.NewScript(`
local over = 0
for i = 1, #KEYS do
  local n = redis.call('INCR', KEYS[i])
  if n == 1 then redis.call('PEXPIRE', KEYS[i], ARGV[1]) end
  if n > tonumber(ARGV[i + 1]) then over = 1 end
end
if over == 1 then
  -- A refused attempt is never made, so it counts nowhere (fans sharing the address are not
  -- locked out by one session's refused tries).
  for i = 1, #KEYS do redis.call('DECR', KEYS[i]) end
end
return over`)

// Begin counts an attempt; it reports false when the client, session or event is over its limit
// (the attempt is then refused without looking the code up). Without Redis it allows (the code
// itself is still checked on the server).
func (g *Guard) Begin(ctx context.Context, client, session, event string) (*Attempt, bool) {
	if g == nil || g.Redis == nil {
		return &Attempt{}, true
	}
	var keys []string
	var limits []any
	add := func(kind, v string, lim int64) {
		if v == "" {
			return
		}
		k, _ := redisx.PlatformKey("codeguess", kind, v)
		keys = append(keys, k)
		limits = append(limits, lim)
	}
	add("s", session, or(g.SessionLimit, 10))
	add("c", ClientOf(client), or(g.ClientLimit, 50))
	add("e", event, or(g.EventLimit, 5000))
	if len(keys) == 0 {
		return &Attempt{}, true
	}
	args := append([]any{g.window().Milliseconds()}, limits...)
	over, err := attemptScript.Run(ctx, g.Redis, keys, args...).Int()
	a := &Attempt{g: g, keys: keys}
	if err != nil {
		return a, true
	}
	if over == 1 {
		codesRateLimited.Inc()
		if g.Log != nil {
			g.Log.Warn("code guessing limit reached", "event", event, "client", ClientOf(client))
		}
		return a, false
	}
	return a, true
}

// Settle takes an attempt that was not a guess off the counters.
func (a *Attempt) Settle(ctx context.Context, guess bool) {
	if a == nil || a.g == nil || a.g.Redis == nil || guess {
		return
	}
	pipe := a.g.Redis.Pipeline()
	for _, k := range a.keys {
		pipe.Decr(ctx, k)
	}
	_, _ = pipe.Exec(ctx)
}
