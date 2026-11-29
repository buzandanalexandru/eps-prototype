// Command worker runs the background work of the sales side (step 4): the hold sweeper, the payment
// reconciler, the instalment runner and the plan defaults, the outbox relay to Redis Streams, the
// purge of old idempotency keys and webhook ids, the issuer (step 7: tickets from order.paid, with
// its backstop and the one-off backfill of orders step 4's stub marked issued), and step 5's shard sweeper, inventory reconciler, queue audit
// and pass/cap ends. Each loop has its own small connection pool (review M1), so a
// slow provider never starves the sweeper.
package main

import (
	"context"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/botdefence"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/health"
	"github.com/buzandanalexandru/eps-prototype/services/internal/inventory"
	"github.com/buzandanalexandru/eps-prototype/services/internal/live"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/onsale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/queue"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/service"
	"github.com/buzandanalexandru/eps-prototype/services/internal/simulation"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
	"github.com/buzandanalexandru/eps-prototype/services/internal/wire"
)

func poolFor(ctx context.Context, name string, def int32) *pgxpool.Pool {
	n := def
	if v, err := strconv.Atoi(os.Getenv("WORKER_POOL_" + name)); err == nil && v > 0 && v <= 20 {
		n = int32(v)
	}
	p, err := db.Open(ctx, os.Getenv("DATABASE_URL"), n)
	if err != nil {
		return nil
	}
	return p
}

func main() {
	log := service.Logger("worker")
	wire.RequireMACKey(log)
	// Step 10: the key of webhook endpoints' secrets (the sender signs with them); outside
	// EPS_ENV=dev the worker stops without it.
	webhookKey := wire.WebhookKey(log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool := service.Postgres(ctx, log)
	rdb := service.Redis(log)
	checks := []health.Checker{health.Postgres(pool), health.Redis(rdb)}
	if pool != nil && rdb != nil {
		snaps := snapshot.NewStore(snapshot.RehearsalSource{Inner: snapshot.DBSource{Pool: pool}, Pool: pool}, rdb, log, snapshot.Options{MACKey: []byte(os.Getenv("SNAPSHOT_CACHE_KEY"))})
		svc, _ := wire.Build(pool, rdb, snaps, log)
		// Loops with their own pools (falling back to the shared one).
		with := func(name string, def int32) (*wire.Services, *pgxpool.Pool) {
			p := poolFor(ctx, name, def)
			if p == nil {
				return svc, pool
			}
			s2, _ := wire.Build(p, rdb, snaps, log)
			return s2, p
		}
		sweep, _ := with("SWEEPER", 2)
		recon, _ := with("RECONCILER", 2)
		inst, _ := with("INSTALMENTS", 1)
		_, relayPool := with("RELAY", 1)
		host, _ := os.Hostname()
		// Step 10: the sales roll-up and webhooks, each on its own small pool.
		_, growthPool := with("GROWTH", 2)
		growthApplier := &growth.Applier{Svc: &growth.Service{Pool: growthPool}, Snaps: snaps, Log: log}
		_, hooksPool := with("WEBHOOKS", 2)
		hooksSvc := wire.Webhooks(hooksPool, rdb, webhookKey, log)
		// Every loop below is a singleton: with two worker replicas (review spec M6) only the holder
		// of the worker lease runs them, the other is a hot standby that takes over within seconds.
		// The order-event consumers run on both (consumer groups share the work).
		inv := &inventory.Sharded{Redis: rdb, LiveOrders: sweep.Checkout.LiveHoldRefs}
		// Step 7: the tickets service of the issuer, the backstop and the backfill (its own pool).
		issueSvc, _ := with("ISSUER", 4)
		ts := wire.Tickets(issueSvc.Checkout.Pool, rdb, snaps, issueSvc, nil, log)
		go leader(ctx, rdb, host, log, func(lctx context.Context) {
			go (&checkout.Sweeper{Svc: sweep.Checkout, Log: log, Index: inv}).Run(lctx, time.Second)
			go (&payments.Reconciler{Svc: recon.Payments, Log: log}).Run(lctx, 5*time.Second)
			go (&checkout.InstalmentRunner{Svc: inst.Checkout, Charger: inst.Payments, Log: log}).Run(lctx, 5*time.Second)
			go every(lctx, time.Minute, func() { _, _ = (&checkout.DefaultRunner{Svc: inst.Checkout, Log: log}).RunOnce(lctx) })
			go (&outbox.Relay{Pool: relayPool, Redis: rdb, Log: log}).Run(lctx, 200*time.Millisecond)
			go every(lctx, 10*time.Minute, func() {
				_ = db.WithTx(lctx, pool, db.RoleCore, "", func(tx pgx.Tx) error {
					var a, b int64
					if err := tx.QueryRow(lctx, "select idempotency_keys, webhook_events from sales.purge_expired()").Scan(&a, &b); err != nil {
						return err
					}
					log.Info("purged", "idempotency_keys", a, "webhook_events", b)
					return nil
				})
			})
			// Step 5: the shard sweeper (lapsed shard entries within a second or two, even when the core
			// that took them stopped), the reconciler (every 15 s, one worker at a time), the waiting
			// rooms' audit copy to Postgres, and the end of passes and cap entries from order events.
			go (&inventory.ShardSweeper{Inv: inv, Log: log}).Run(lctx, time.Second)
			go (&inventory.Reconciler{Inv: inv, Pool: recon.Checkout.Pool, Log: log}).Run(lctx, 15*time.Second)
			go (&onsale.Audit{Redis: rdb, Pool: pool, Log: log}).Run(lctx, 2*time.Second)
			salesSvc := wire.SalesService(pool, rdb, snaps)
			go every(lctx, time.Minute, func() { _, _ = salesSvc.RefreshActive(lctx) })
			// Step 6: the live dashboard's frames (every second, watched sales only) and the clean-up
			// of ended rehearsals' Redis data (every 30 s).
			// Its own small pool (review): frames never take the sweepers' or the relay's connections.
			_, aggPool := with("AGGREGATOR", 2)
			agg := &live.Aggregator{Redis: rdb, Pool: aggPool, Sales: salesSvc, Snaps: snaps, Inv: inv, Breaker: &payments.Breaker{Redis: rdb}, Log: log, Parallel: 2}
			if u := os.Getenv("PROMETHEUS_URL"); u != "" {
				agg.Prom = &live.Prom{BaseURL: u}
			}
			go agg.Run(lctx, nil)
			// Step 7: the issuer's backstop (paid orders without tickets 30 s after payment, a lost
			// event) every 15 s, and once per lease the backfill of orders step 4's stub marked
			// issued without tickets.
			// Two minutes after payment: well above the issuer's lag at a peak (recorded in design), so
			// the backstop never races the stream.
			go every(lctx, 15*time.Second, func() {
				if n, err := ts.Backstop(lctx, 2*time.Minute, 200); err != nil {
					log.Warn("issuer backstop", "error", err.Error())
				} else if n > 0 {
					log.Info("issuer backstop issued orders", "orders", n)
				}
			})
			go func() {
				n, err := ts.RunBackfill(lctx)
				if err != nil && lctx.Err() == nil {
					log.Warn("ticket backfill", "error", err.Error(), "orders", n)
					return
				}
				log.Info("ticket backfill done", "orders", n)
			}()
			// Step 8: the squad sweep (activation, deadlines, completion) every 2 s: the core settles a
			// squad at once after a payment, this is the backstop and the deadline clock.
			squadSvc := wire.Squads(sweep.Checkout.Pool, rdb, sweep.Checkout, nil, log)
			go (&squad.Sweeper{Svc: squadSvc, Log: log}).Run(lctx, 2*time.Second)
			// Step 9: the waitlist's allocator (listings the waitlist has first call on, places whose
			// window ended, interrupted allocations, voids) every 2 s, with caps per person as in the
			// core; the resale close sweep, lottery sealing and upgrade-return retries.
			wire.Step9Loops(lctx, sweep.Checkout, sweep.Payments, rdb, snaps, log)
			// Step 10: the roll-up's backstop (a full backfill at the start of the lease, then orders
			// paid in the last 48 hours whose contribution is missing or stale, every minute) and the
			// webhook sender (due deliveries every second, 2 per endpoint at once).
			go growthApplier.Run(lctx, time.Minute)
			go hooksSvc.Run(lctx, time.Second)
			cleaner := &simulation.Cleaner{Pool: pool, Redis: rdb, Sales: salesSvc, Log: log}
			go every(lctx, 30*time.Second, func() {
				if _, err := cleaner.RunOnce(lctx); err != nil {
					log.Warn("rehearsal clean-up", "error", err.Error())
				}
			})
		})
		registerGauges(ctx, pool)
		squad.RegisterGauges()
		// Step 7: the issuer (it replaces step 4's stub, under the same consumer group): order.paid
		// issues tickets, instalment events suspend and lift them, cancellations and refunds cancel
		// them, a claim moves them. Up to 8 entries at once, on its own pool.
		// Parallel matches the issuer's pool (WORKER_POOL_ISSUER, 4): no entry waits for a connection.
		issuer := &outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "issuer", Name: host, Log: log, Handle: ts.HandleEvent, Parallel: 4}
		go issuer.Run(ctx)
		life := &onsale.Lifecycle{Checkout: svc.Checkout, Engine: &queue.Engine{Redis: rdb}, Caps: &botdefence.Caps{Redis: rdb}}
		go (&outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "onsale", Name: host, Log: log, Handle: life.Handle}).Run(ctx)
		// Step 10: the growth roll-up (idempotent: each order's contribution is recomputed from the
		// order under a row lock) and the webhook fan-out (one delivery per event and endpoint).
		go (&outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "growth-rollups", Name: host, Log: log, Handle: growthApplier.Handle, Batch: growthApplier.HandleBatch}).Run(ctx)
		go (&outbox.Consumer{Redis: rdb, Topic: outbox.TopicOrders, Group: "webhooks", Name: host, Log: log, Handle: hooksSvc.Handle}).Run(ctx)
		log.Info("worker loops started", "sweeper", "1s", "reconciler", "5s", "instalments", "5s", "relay", "200ms")
	}
	service.Serve(log, service.SimpleHandler("worker", log, checks, nil, nil))
}

func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}

// registerGauges samples the outbox backlog and unresolved attempts every 10 s (metrics).
func registerGauges(ctx context.Context, pool *pgxpool.Pool) {
	var pending, oldest, unresolved atomic.Uint64
	load := func(v *atomic.Uint64) func() float64 { return func() float64 { return math.Float64frombits(v.Load()) } }
	metrics.NewGauge("eps_outbox_pending", load(&pending))
	metrics.NewGauge("eps_outbox_oldest_seconds", load(&oldest))
	metrics.NewGauge("eps_payment_attempts_unresolved", load(&unresolved))
	// Step 7 review M6: the issuer's backlog and its oldest wait, and stale door devices.
	// Step 10 review: the webhook backlog due now and its oldest wait.
	var hookDue, hookOldest atomic.Uint64
	metrics.NewGauge("eps_webhook_due_backlog", load(&hookDue))
	metrics.NewGauge("eps_webhook_oldest_due_seconds", load(&hookOldest))
	var unissued, unissuedAge, staleDoors atomic.Uint64
	metrics.NewGauge("eps_tickets_paid_unissued", load(&unissued))
	metrics.NewGauge("eps_tickets_paid_unissued_oldest_seconds", load(&unissuedAge))
	metrics.NewGauge("eps_door_devices_stale", load(&staleDoors))
	go every(ctx, 10*time.Second, func() {
		_ = db.WithTx(ctx, pool, db.RoleCore, "", func(tx pgx.Tx) error {
			var p, u int64
			var o float64
			if err := tx.QueryRow(ctx, "select pending, oldest_seconds from sales.outbox_backlog()").Scan(&p, &o); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "select sales.unresolved_count()").Scan(&u); err != nil {
				return err
			}
			var pu, sd int64
			var pa float64
			if err := tx.QueryRow(ctx, "select paid_unissued, oldest_seconds, stale_devices from sales.ticket_backlog()").Scan(&pu, &pa, &sd); err == nil {
				unissued.Store(math.Float64bits(float64(pu)))
				unissuedAge.Store(math.Float64bits(pa))
				staleDoors.Store(math.Float64bits(float64(sd)))
			}
			var hd int64
			var ho float64
			if err := tx.QueryRow(ctx, "select due, oldest_seconds from sales.webhook_backlog()").Scan(&hd, &ho); err == nil {
				hookDue.Store(math.Float64bits(float64(hd)))
				hookOldest.Store(math.Float64bits(ho))
			}
			pending.Store(math.Float64bits(float64(p)))
			oldest.Store(math.Float64bits(o))
			unresolved.Store(math.Float64bits(float64(u)))
			return nil
		})
	})
}

// leader runs f while this worker holds the worker lease (renewed every 3 s, 10 s life); f's
// context ends when the lease is lost.
func leader(ctx context.Context, rdb *redis.Client, host string, log *slog.Logger, f func(context.Context)) {
	key, _ := redisx.PlatformKey("worker-lease")
	me := host + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	renew := redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PEXPIRE', KEYS[1], ARGV[2]) end return 0`)
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	var cancel context.CancelFunc
	for {
		ok, err := rdb.SetNX(ctx, key, me, 10*time.Second).Result()
		if err == nil && !ok {
			n, _ := renew.Run(ctx, rdb, []string{key}, me, 10000).Int()
			ok = n == 1
		}
		switch {
		case ok && cancel == nil:
			var lctx context.Context
			lctx, cancel = context.WithCancel(ctx)
			log.Info("worker lease taken: running the loops")
			f(lctx)
		case !ok && cancel != nil && err == nil:
			log.Warn("worker lease lost: loops stopped")
			cancel()
			cancel = nil
		}
		select {
		case <-ctx.Done():
			if cancel != nil {
				cancel()
			}
			return
		case <-t.C:
		}
	}
}
