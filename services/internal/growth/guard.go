package growth

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
)

// Guard limits code guessing (promoter-hub spec, design risks): wrong codes are counted per client
// address and per browser session in a 10-minute window; once either reaches the limit, every code
// check and every hold with a code from it is refused until the window ends. Right codes are not
// counted, so a fan typing their code once is never slowed.
type Guard struct {
	Redis *redis.Client
	// Limit is the number of wrong codes per window (default 10).
	Limit  int64
	Window time.Duration
}

var codesRateLimited = metrics.NewCounter("eps_promo_codes_rate_limited_total", "Code checks and holds refused for too many wrong codes.")

func (g *Guard) keys(client, session string) []string {
	var out []string
	if client != "" {
		k, _ := redisx.PlatformKey("codeguess", "c", client)
		out = append(out, k)
	}
	if session != "" {
		k, _ := redisx.PlatformKey("codeguess", "s", session)
		out = append(out, k)
	}
	return out
}

func (g *Guard) limit() int64 {
	if g.Limit > 0 {
		return g.Limit
	}
	return 10
}

func (g *Guard) window() time.Duration {
	if g.Window > 0 {
		return g.Window
	}
	return 10 * time.Minute
}

// Allowed reports whether a client may try a code now. Without Redis it allows (fail open on the
// limiter only: the code itself is still checked on the server).
func (g *Guard) Allowed(ctx context.Context, client, session string) bool {
	if g == nil || g.Redis == nil {
		return true
	}
	for _, k := range g.keys(client, session) {
		n, err := g.Redis.Get(ctx, k).Int64()
		if err == nil && n >= g.limit() {
			codesRateLimited.Inc()
			return false
		}
	}
	return true
}

// Wrong counts a wrong code.
func (g *Guard) Wrong(ctx context.Context, client, session string) {
	if g == nil || g.Redis == nil {
		return
	}
	for _, k := range g.keys(client, session) {
		pipe := g.Redis.TxPipeline()
		pipe.Incr(ctx, k)
		pipe.ExpireNX(ctx, k, g.window())
		_, _ = pipe.Exec(ctx)
	}
}
