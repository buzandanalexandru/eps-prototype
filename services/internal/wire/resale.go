package wire

import (
	"context"
	"crypto/rand"
	"crypto/hmac"
	"crypto/sha256"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/coreapi"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
	"github.com/buzandanalexandru/eps-prototype/services/internal/upgrade"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

// specials installs step 9's completion of resale and upgrade orders on a checkout service: every
// process whose checkout can complete a payment (the core, the worker's reconciler and sweeps)
// needs them, so Build sets them.
func specials(pool *pgxpool.Pool, co *checkout.Service, snaps checkout.SnapshotSource, log *slog.Logger) (*resale.Service, *upgrade.Service) {
	rs := &resale.Service{Pool: pool, Snaps: snaps, Checkout: co, Secret: IdentitySecret(), Log: log}
	us := &upgrade.Service{Pool: pool, Snaps: snaps, Checkout: co, Log: log}
	if r, ok := co.Inv.(checkout.UnitReturner); ok {
		us.Returns = r
	}
	co.Specials = map[string]checkout.Special{checkout.KindResale: resale.Special{S: rs}, checkout.KindUpgrade: upgrade.Special{S: us}}
	return rs, us
}

// CapGate is the on-sale gate's cap check without the waiting room's pass keys (the worker's
// waitlist allocation checks caps per person like the core).
func CapGate(pool *pgxpool.Pool, rdb *redis.Client, snaps *snapshot.Store, co *checkout.Service) *onsale.Gate {
	return &onsale.Gate{Sales: SalesService(pool, rdb, snaps), Redis: rdb, Pool: pool, Checkout: co, Secret: IdentitySecret()}
}

// lotteryCodeKey derives the key of lottery access codes from ORDER_LINK_KEY (no new secret; every
// core of an environment agrees). Without it (EPS_ENV=dev only: Build stops a core elsewhere) the
// key is random per process (review 24): codes shown before a restart stop working after it.
func lotteryCodeKey() []byte {
	base := os.Getenv("ORDER_LINK_KEY")
	if base == "" {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			panic(err)
		}
		return k
	}
	m := hmac.New(sha256.New, []byte(base))
	m.Write([]byte("eps-lottery-codes-v1"))
	return m.Sum(nil)
}

// authorisers are the simulated providers that pre-authorise (the waitlist).
func authorisers(ps *payments.Service) map[string]payments.Authoriser {
	out := map[string]payments.Authoriser{}
	for id, p := range ps.Providers {
		if a, ok := p.(payments.Authoriser); ok {
			out[id] = a
		}
	}
	return out
}

// Step9Loops runs the worker's step 9 loops on the lease holder: the waitlist allocator (every 2
// s), the resale close sweep (30 s), lottery sealing (5 s) and the retry of upgrade returns (30 s).
func Step9Loops(ctx context.Context, co *checkout.Service, ps *payments.Service, rdb *redis.Client, snaps *snapshot.Store, log *slog.Logger) {
	rs := &resale.Service{Pool: co.Pool, Snaps: snaps, Checkout: co, Caps: CapGate(co.Pool, rdb, snaps, co), Redis: rdb, Secret: IdentitySecret(), Log: log}
	go Waitlist(co, ps, rs, log).Run(ctx)
	lo := &lottery.Service{Pool: co.Pool, Snaps: snaps, Checkout: co, Secret: IdentitySecret(), Log: log}
	us := &upgrade.Service{Pool: co.Pool, Snaps: snaps, Checkout: co, Log: log}
	if r, ok := co.Inv.(checkout.UnitReturner); ok {
		us.Returns = r
	}
	loop := func(d time.Duration, name string, f func(context.Context) (int, error)) {
		go func() {
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if _, err := f(ctx); err != nil && ctx.Err() == nil {
						log.Warn(name, "error", err.Error())
					}
				}
			}
		}()
	}
	loop(30*time.Second, "resale close sweep", rs.CloseSweep)
	loop(5*time.Second, "lottery seal", lo.SealDue)
	loop(30*time.Second, "upgrade returns", us.ReturnDue)
}

// Waitlist is the waitlist service (the core's join and leave, the worker's allocator).
func Waitlist(co *checkout.Service, ps *payments.Service, rs *resale.Service, log *slog.Logger) *waitlist.Service {
	return &waitlist.Service{Pool: co.Pool, Snaps: co.Snaps, Checkout: co, Resale: rs, Providers: authorisers(ps), Preferred: ps.Preferred, Log: log}
}

// Resale wires step 9 into a core: resale and transfers (with the tickets service and the on-sale
// gate's caps), the waitlist, lotteries (the checkout's access gate) and upgrades, and the trip
// wallet's resale, transfer and upgrade state.
func Resale(rdb *redis.Client, co *checkout.Service, ps *payments.Service, ts *tickets.Service, gate *onsale.Gate, log *slog.Logger) *coreapi.Resale {
	rs, us := specials(co.Pool, co, co.Snaps, log)
	rs.Tickets, rs.Redis = ts, rdb
	us.Tickets = ts
	if gate != nil {
		rs.Caps = gate
	}
	wl := Waitlist(co, ps, rs, log)
	lo := &lottery.Service{Pool: co.Pool, Snaps: co.Snaps, Checkout: co, CodeKey: lotteryCodeKey(), Secret: IdentitySecret(), Log: log}
	if gate != nil {
		lo.Caps = gate
	}
	co.Access = lo
	// A listing the waitlist has first call on is offered at once (the worker's loop is the backstop).
	rs.Listed = func(ctx context.Context, org, listing string) {
		go func() { _, _ = wl.Allocate(context.WithoutCancel(ctx), org, listing) }()
	}
	ts.Extras = func(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, snap *snapshot.Snapshot, it *tickets.Item) {
		rs.Extras(ctx, tx, t, snap, it)
		us.Offers(ctx, tx, t, it)
	}
	ts.Listed = rs.IsListed
	ts.Moved = rs.Moved
	return &coreapi.Resale{Resale: rs, Waitlist: wl, Lottery: lo, Upgrade: us}
}
