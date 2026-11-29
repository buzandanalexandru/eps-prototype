package wire

import (
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/coreapi"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/webhooks"
)

// WebhookKey is WEBHOOK_SECRET_KEY (32 bytes in hex, from eps-runtime: the core encrypts endpoint
// secrets with it, the worker decrypts them to sign). Outside EPS_ENV=dev a missing or malformed
// key stops the service (fail closed); dev uses a fixed development key.
func WebhookKey(log *slog.Logger) []byte {
	v := os.Getenv("WEBHOOK_SECRET_KEY")
	if v == "" && env("EPS_ENV", "dev") == "dev" {
		log.Warn("WEBHOOK_SECRET_KEY not set (dev): webhook secrets use the development key")
		return webhooks.DevKey()
	}
	k, err := webhooks.ParseKey(v)
	if err != nil {
		log.Error("webhook secret key", "error", err.Error())
		os.Exit(1)
	}
	return k
}

// WebhookPolicy is where deliveries may go: https and public addresses only, except EPS_ENV=dev
// (local development and its tests), which also allows http and private or loopback addresses.
func WebhookPolicy() webhooks.Policy {
	return webhooks.Policy{AllowPrivate: env("EPS_ENV", "dev") == "dev", Platform: webhooks.PlatformFrom(os.Getenv("EPS_INGRESS_IPS"))}
}

// Webhooks is the webhook service of the core (endpoints, test events, the demo receiver) and the
// worker (deliveries).
func Webhooks(pool *pgxpool.Pool, rdb *redis.Client, key []byte, log *slog.Logger) *webhooks.Service {
	s := &webhooks.Service{Pool: pool, Key: key, Policy: WebhookPolicy(), Log: log}
	if rdb != nil {
		s.Redis = rdb
	}
	return s
}

// Growth is step 10 in the core: codes and attribution at hold time (the checkout's Promo), the
// code-guessing guard, promoters, figures, the audience and webhooks.
func Growth(pool *pgxpool.Pool, rdb *redis.Client, co *checkout.Service, key []byte, log *slog.Logger) *coreapi.Growth {
	svc := &growth.Service{Pool: pool, Log: log}
	if co != nil {
		co.Promo = svc
	}
	return &coreapi.Growth{Svc: svc, Guard: &growth.Guard{Redis: rdb, Log: log}, Webhooks: Webhooks(pool, rdb, key, log)}
}
