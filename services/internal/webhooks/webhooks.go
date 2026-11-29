package webhooks

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mrand "math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
)

// EventTypes an endpoint may subscribe to (order events of the organiser's own orders), plus the
// test event the Studio sends.
var EventTypes = []string{"order.paid", "order.issued", "order.expired", "order.refunded", "order.cancelled"}

// TestType is the Studio's test event.
const TestType = "test.ping"

// Retry schedule (design D4): 6 attempts in all, then failed; each wait gets ±20% jitter.
var Backoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}

// MaxAttempts is the number of attempts before a delivery fails.
const MaxAttempts = 6

// DisableAfter consecutive failed attempts disable an endpoint (flagged on the screen).
const DisableAfter = 20

// LogEntries is how many attempts a delivery's log keeps; DeliveriesKept how many deliveries an
// endpoint's log keeps (older ones are deleted by the sender).
const (
	LogEntries     = 12
	DeliveriesKept = 200
	SinkKept       = 50
)

// Service holds the endpoints, deliveries and sender.
type Service struct {
	Pool   *pgxpool.Pool
	Key    []byte // WEBHOOK_SECRET_KEY: 32 bytes (AES-256-GCM)
	Policy Policy
	Log    *slog.Logger
	Now    func() time.Time
	// Client overrides the delivery client (tests).
	Client *http.Client
	// Jitter returns a factor in [0.8, 1.2] (tests make it 1).
	Jitter func() float64
	// Redis carries the endpoints' version per organiser (the fan-out's cache is dropped when an
	// endpoint changes); nil: the cache lives 5 seconds.
	Redis redisVersions

	once   sync.Once
	client *http.Client
	cache  sync.Map // organiser → cached active endpoints
}

// redisVersions is the part of Redis the endpoint cache uses.
type redisVersions interface {
	Get(ctx context.Context, key string) *redis.StringCmd
	Incr(ctx context.Context, key string) *redis.IntCmd
}

// Limits (step 10 review).
const (
	// MaxPending deliveries per endpoint: beyond it new events are not queued for it (counted).
	MaxPending = 5000
	// TestsPerMinute and RedeliveriesPerMinute per endpoint.
	TestsPerMinute        = 5
	RedeliveriesPerMinute = 20
	// PerEndpoint deliveries in flight at once; Workers in all.
	PerEndpoint = 2
	Workers     = 16
)

var (
	deliveriesSent   = metrics.NewCounter("eps_webhook_attempts_total", "Webhook delivery attempts.")
	deliveriesOK     = metrics.NewCounter("eps_webhook_delivered_total", "Webhook deliveries answered with a 2xx.")
	deliveriesFailed = metrics.NewCounter("eps_webhook_failed_total", "Webhook deliveries that failed all their attempts.")
	endpointsOff     = metrics.NewCounter("eps_webhook_endpoints_disabled_total", "Webhook endpoints disabled after consecutive failures.")
	targetsRefused   = metrics.NewCounter("eps_webhook_targets_refused_total", "Webhook attempts refused before sending (scheme, private or unresolvable address).")
	overCap          = metrics.NewCounter("eps_webhook_dropped_over_cap_total", "Webhook events not queued because the endpoint already had the most pending deliveries.")
	sinkUnverified   = metrics.NewCounter("eps_webhook_sink_unverified_total", "Deliveries to the demo receiver whose signature did not verify (counted, never stored).")
)

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	s.once.Do(func() { s.client = s.Policy.Client() })
	return s.client
}

// ParseKey reads WEBHOOK_SECRET_KEY: 64 hex characters (32 bytes).
func ParseKey(v string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(v))
	if err != nil || len(b) != 32 {
		return nil, errors.New("webhooks: WEBHOOK_SECRET_KEY must be 32 bytes in hex")
	}
	return b, nil
}

// DevKey is the fixed key of EPS_ENV=dev without WEBHOOK_SECRET_KEY (never used elsewhere).
func DevKey() []byte {
	h := sha256.Sum256([]byte("eps-dev-webhook-secret-key"))
	return h[:]
}

// keyID is the key a secret was sealed with (the first byte of the stored value), so a later key can
// be added without re-sealing: 1 = WEBHOOK_SECRET_KEY.
const keyID byte = 1

func (s *Service) gcm() (cipher.AEAD, error) {
	if len(s.Key) != 32 {
		return nil, errors.New("webhooks: no secret key")
	}
	blk, err := aes.NewCipher(s.Key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// aad binds a sealed secret to its organiser and endpoint: a value copied to another row opens
// nowhere.
func aad(org, endpoint string) []byte { return []byte(org + "|" + endpoint) }

func (s *Service) seal(org, endpoint string, plain []byte) ([]byte, error) {
	g, err := s.gcm()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{keyID}, nonce...)
	return g.Seal(out, nonce, plain, aad(org, endpoint)), nil
}

func (s *Service) open(org, endpoint string, ct []byte) ([]byte, error) {
	g, err := s.gcm()
	if err != nil {
		return nil, err
	}
	if len(ct) < 1+g.NonceSize() || ct[0] != keyID {
		return nil, errors.New("webhooks: unknown secret key")
	}
	n := 1 + g.NonceSize()
	return g.Open(nil, ct[1:n], ct[n:], aad(org, endpoint))
}

func versionKey(org string) string {
	k, _ := redisx.Key(org, "", "webhookver")
	return k
}

// touched drops the fan-out's cache of an organiser's endpoints everywhere.
func (s *Service) touched(ctx context.Context, org string) {
	s.cache.Delete(org)
	if s.Redis != nil {
		_ = s.Redis.Incr(ctx, versionKey(org)).Err()
	}
}

type cached struct {
	ver   string
	at    time.Time
	types map[string]bool // event types some active endpoint takes
}

// activeTypes is which event types the organiser's active endpoints take, cached until an endpoint
// changes (Redis version) or for 60 seconds (5 without Redis).
func (s *Service) activeTypes(ctx context.Context, org string) (map[string]bool, error) {
	ver := ""
	ttl := 5 * time.Second
	if s.Redis != nil {
		v, err := s.Redis.Get(ctx, versionKey(org)).Result()
		if err == nil || errors.Is(err, redis.Nil) {
			ver, ttl = v, time.Minute
		}
	}
	if c, ok := s.cache.Load(org); ok {
		cc := c.(cached)
		if cc.ver == ver && time.Since(cc.at) < ttl {
			return cc.types, nil
		}
	}
	types := map[string]bool{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select distinct unnest(event_types) from sales.webhook_endpoints where state = 'active'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				return err
			}
			types[t] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	s.cache.Store(org, cached{ver: ver, at: time.Now(), types: types})
	return types, nil
}

func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b)
}

// Sign is the v1 signature: hex HMAC-SHA256(secret, timestamp + "." + body).
func Sign(secret string, ts int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// Verify checks an EPS-Signature header (one or more "v1=<hex>", comma-separated) against a
// secret, and the timestamp against a 5-minute tolerance (replay protection; receivers also
// deduplicate on EPS-Webhook-Id).
func Verify(secret, header, timestamp string, body []byte, now time.Time) bool {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if d := now.Sub(time.Unix(ts, 0)); d > 5*time.Minute || d < -5*time.Minute {
		return false
	}
	want := Sign(secret, ts, body)
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "v1="); ok && hmac.Equal([]byte(v), []byte(want)) {
			return true
		}
	}
	return false
}

func problem(status int, code, msg string) *apperr.Problem {
	return apperr.New(status, code, msg, false)
}

// Endpoint is an endpoint as the Studio sees it (never its secret).
type Endpoint struct {
	ID                  string     `json:"id"`
	URL                 string     `json:"url"`
	EventTypes          []string   `json:"eventTypes"`
	State               string     `json:"state"`
	ConsecutiveFailures int        `json:"consecutiveFailures"`
	DisabledReason      *string    `json:"disabledReason,omitempty"`
	PreviousSecretUntil *time.Time `json:"previousSecretUntil,omitempty"`
	CreatedAt           time.Time  `json:"createdAt"`
	Deliveries          []Delivery `json:"deliveries"`
	Sink                []Receipt  `json:"sink,omitempty"`
}

// Attempt is one try in a delivery's log.
type Attempt struct {
	At     time.Time `json:"at"`
	Status int       `json:"status"`
	Error  string    `json:"error,omitempty"`
	Ms     int64     `json:"ms"`
}

// Delivery is one event to one endpoint.
type Delivery struct {
	ID          string     `json:"id"`
	EventID     string     `json:"eventId"`
	EventType   string     `json:"eventType"`
	State       string     `json:"state"`
	Attempts    int        `json:"attempts"`
	NextAt      *time.Time `json:"nextAt,omitempty"`
	LastStatus  *int       `json:"lastStatus,omitempty"`
	LastError   *string    `json:"lastError,omitempty"`
	Log         []Attempt  `json:"log"`
	CreatedAt   time.Time  `json:"createdAt"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
}

// Receipt is what the demo receiver got.
type Receipt struct {
	EventID    string    `json:"eventId"`
	EventType  string    `json:"eventType"`
	Verified   bool      `json:"verified"`
	ReceivedAt time.Time `json:"receivedAt"`
}

func validTypes(in []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, t := range in {
		ok := false
		for _, e := range EventTypes {
			if t == e {
				ok = true
			}
		}
		if !ok {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_request", "Unknown event type: "+t)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, problem(http.StatusUnprocessableEntity, "invalid_request", "Choose at least one event type.")
	}
	return out, nil
}

// TargetProblem is the answer for an address refused at save time.
func TargetProblem(err error) *apperr.Problem {
	msg := "This address cannot receive webhooks."
	switch {
	case errors.Is(err, ErrScheme):
		msg = "Webhook addresses must use https://."
	case errors.Is(err, ErrPrivate):
		msg = "This address points to a private, loopback or link-local network."
	case errors.Is(err, ErrResolve):
		msg = "This host name does not resolve."
	}
	return apperr.New(http.StatusUnprocessableEntity, "EPS-WEBHOOK-TARGET", msg, false).With("field", "url")
}

// MaxEndpoints per organiser.
const MaxEndpoints = 10

// Create adds an endpoint; the secret is in the answer once and stored only encrypted.
func (s *Service) Create(ctx context.Context, org, rawURL string, types []string) (*Endpoint, string, error) {
	u, err := s.Policy.Check(ctx, rawURL)
	if err != nil {
		return nil, "", TargetProblem(err)
	}
	ts, err := validTypes(types)
	if err != nil {
		return nil, "", err
	}
	secret := newSecret()
	e := &Endpoint{ID: uuid.NewString(), URL: u.String(), EventTypes: ts, State: "active", Deliveries: []Delivery{}}
	ct, err := s.seal(org, e.ID, []byte(secret))
	if err != nil {
		return nil, "", err
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		// The cap holds under concurrent adds: one add per organiser at a time.
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('eps-webhooks:' || $1, 0))`, org); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "select count(*) from sales.webhook_endpoints").Scan(&n); err != nil {
			return err
		}
		if n >= MaxEndpoints {
			return problem(http.StatusConflict, "conflict", fmt.Sprintf("At most %d webhook endpoints.", MaxEndpoints))
		}
		return tx.QueryRow(ctx, `insert into sales.webhook_endpoints (id, organiser_id, url, event_types, secret_ct) values ($1, $2, $3, $4, $5) returning created_at`,
			e.ID, org, e.URL, ts, ct).Scan(&e.CreatedAt)
	})
	if err != nil {
		return nil, "", err
	}
	s.touched(ctx, org)
	return e, secret, nil
}

// Rotate gives an endpoint a new secret (in the answer once); the previous one also signs for 24
// hours, so the receiver can switch without missing a delivery.
func (s *Service) Rotate(ctx context.Context, org, id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", problem(http.StatusNotFound, "not_found", "Not found.")
	}
	secret := newSecret()
	ct, err := s.seal(org, id, []byte(secret))
	if err != nil {
		return "", err
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var until *time.Time
		if err := tx.QueryRow(ctx, `select prev_valid_until from sales.webhook_endpoints where id = $1 for update`, id).Scan(&until); err != nil {
			return problem(http.StatusNotFound, "not_found", "Not found.")
		}
		// One overlap at a time (step 10 review): a second rotation would drop a secret the
		// receiver may still be switching from.
		if until != nil && until.After(s.now()) {
			return problem(http.StatusConflict, "EPS-WEBHOOK-ROTATING", "The previous secret still signs until its 24 hours end; rotate again after that.").With("until", until.UTC())
		}
		_, err := tx.Exec(ctx, `update sales.webhook_endpoints set prev_secret_ct = secret_ct, prev_valid_until = now() + interval '24 hours', secret_ct = $2 where id = $1`, id, ct)
		return err
	})
	return secret, err
}

// SetState turns an endpoint on (its failure count starts again) or off.
func (s *Service) SetState(ctx context.Context, org, id string, active bool) error {
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		q := `update sales.webhook_endpoints set state = 'disabled', disabled_reason = 'by the organiser' where id = $1`
		if active {
			q = `update sales.webhook_endpoints set state = 'active', disabled_reason = null, consecutive_failures = 0 where id = $1`
		}
		tag, err := tx.Exec(ctx, q, id)
		if err == nil && tag.RowsAffected() == 0 {
			return problem(http.StatusNotFound, "not_found", "Not found.")
		}
		if err != nil {
			return err
		}
		return parkTx(ctx, tx, id, !active)
	})
	if err == nil {
		s.touched(ctx, org)
	}
	return err
}

// parkTx moves a disabled endpoint's waiting deliveries out of the way (never due) and brings them
// back, due now, when it is turned on again (step 10 review).
func parkTx(ctx context.Context, tx pgx.Tx, endpoint string, park bool) error {
	q := `update sales.webhook_deliveries set next_at = 'infinity' where endpoint_id = $1 and state = 'pending'`
	if !park {
		q = `update sales.webhook_deliveries set next_at = now() where endpoint_id = $1 and state = 'pending' and next_at = 'infinity'`
	}
	_, err := tx.Exec(ctx, q, endpoint)
	return err
}

// Delete removes an endpoint and its log.
func (s *Service) Delete(ctx context.Context, org, id string) error {
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `delete from sales.webhook_endpoints where id = $1`, id)
		if err == nil && tag.RowsAffected() == 0 {
			return problem(http.StatusNotFound, "not_found", "Not found.")
		}
		return err
	})
	if err == nil {
		s.touched(ctx, org)
	}
	return err
}

func scanDeliveries(rows pgx.Rows) ([]Delivery, error) {
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		var log []byte
		if err := rows.Scan(&d.ID, &d.EventID, &d.EventType, &d.State, &d.Attempts, &d.NextAt, &d.LastStatus, &d.LastError, &log, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(log, &d.Log)
		if d.Log == nil {
			d.Log = []Attempt{}
		}
		if d.State != "pending" {
			d.NextAt = nil
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const deliveryCols = `id::text, event_id::text, event_type, state, attempts, case when next_at = 'infinity' then null else next_at end, last_status, last_error, log, created_at, delivered_at`

// List is the organiser's endpoints with their last 20 deliveries (and demo receipts).
func (s *Service) List(ctx context.Context, org string) ([]Endpoint, error) {
	out := []Endpoint{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, url, event_types, state, consecutive_failures, disabled_reason, case when prev_valid_until > now() then prev_valid_until end, created_at
			from sales.webhook_endpoints order by created_at, id`)
		if err != nil {
			return err
		}
		for rows.Next() {
			e := Endpoint{Deliveries: []Delivery{}}
			if err := rows.Scan(&e.ID, &e.URL, &e.EventTypes, &e.State, &e.ConsecutiveFailures, &e.DisabledReason, &e.PreviousSecretUntil, &e.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			out = append(out, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range out {
			r, err := tx.Query(ctx, `select `+deliveryCols+` from sales.webhook_deliveries where endpoint_id = $1 order by created_at desc, id limit 20`, out[i].ID)
			if err != nil {
				return err
			}
			if out[i].Deliveries, err = scanDeliveries(r); err != nil {
				return err
			}
			sr, err := tx.Query(ctx, `select event_id, event_type, verified, received_at from sales.webhook_sink_receipts where endpoint_id = $1 order by received_at desc limit 10`, out[i].ID)
			if err != nil {
				return err
			}
			for sr.Next() {
				var rc Receipt
				if err := sr.Scan(&rc.EventID, &rc.EventType, &rc.Verified, &rc.ReceivedAt); err != nil {
					sr.Close()
					return err
				}
				out[i].Sink = append(out[i].Sink, rc)
			}
			sr.Close()
			if err := sr.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Body is what a delivery posts.
type Body struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	CreatedAt   time.Time       `json:"created_at"`
	OrganiserID string          `json:"organiser_id"`
	Data        json.RawMessage `json:"data"`
}

// Test queues a test.ping delivery to an endpoint (sent within a second or two).
func (s *Service) Test(ctx context.Context, org, id string) (string, error) {
	ev := uuid.NewString()
	body, _ := json.Marshal(Body{ID: ev, Type: TestType, CreatedAt: s.now().UTC(), OrganiserID: org, Data: json.RawMessage(`{"message":"Test event from EPS Studio"}`)})
	var did string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var state string
		if err := tx.QueryRow(ctx, `select state from sales.webhook_endpoints where id = $1`, id).Scan(&state); err != nil {
			return problem(http.StatusNotFound, "not_found", "Not found.")
		}
		if state != "active" {
			return problem(http.StatusConflict, "conflict", "Turn the endpoint on first.")
		}
		var recent int
		if err := tx.QueryRow(ctx, `select count(*) from sales.webhook_deliveries where endpoint_id = $1 and event_type = $2 and created_at > now() - interval '1 minute'`, id, TestType).Scan(&recent); err != nil {
			return err
		}
		if recent >= TestsPerMinute {
			return problem(http.StatusTooManyRequests, "EPS-WEBHOOK-RATE", fmt.Sprintf("At most %d test events a minute per endpoint.", TestsPerMinute)).With("retryAfter", 60)
		}
		if err := tx.QueryRow(ctx, `insert into sales.webhook_deliveries (organiser_id, endpoint_id, event_id, event_type, payload) values ($1, $2, $3, $4, $5) returning id::text`,
			org, id, ev, TestType, body).Scan(&did); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update sales.webhook_endpoints set pending_count = pending_count + 1 where id = $1`, id)
		return err
	})
	return did, err
}

// Redeliver sends a delivery again with the same event id (a new series of attempts), at most once
// every 10 seconds per delivery and 20 a minute per endpoint.
func (s *Service) Redeliver(ctx context.Context, org, deliveryID string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var endpoint, state string
		var last *time.Time
		if err := tx.QueryRow(ctx, `select endpoint_id::text, state, redelivered_at from sales.webhook_deliveries where id = $1 for update`, deliveryID).Scan(&endpoint, &state, &last); err != nil {
			return problem(http.StatusNotFound, "not_found", "Not found.")
		}
		if state == "pending" {
			return nil
		}
		var recent int
		if err := tx.QueryRow(ctx, `select count(*) from sales.webhook_deliveries where endpoint_id = $1 and redelivered_at > now() - interval '1 minute'`, endpoint).Scan(&recent); err != nil {
			return err
		}
		if (last != nil && s.now().Sub(*last) < 10*time.Second) || recent >= RedeliveriesPerMinute {
			return problem(http.StatusTooManyRequests, "EPS-WEBHOOK-RATE", "Too many redeliveries; wait a moment.").With("retryAfter", 10)
		}
		if _, err := tx.Exec(ctx, `update sales.webhook_deliveries set state = 'pending', attempts = 0, next_at = now(), delivered_at = null, redelivered_at = now() where id = $1`, deliveryID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update sales.webhook_endpoints set pending_count = pending_count + 1 where id = $1`, endpoint)
		return err
	})
}

// Handle is the worker's webhooks consumer: one delivery per subscribed active endpoint of the
// event's own organiser (row-level security keeps every other organiser's endpoints out), created
// once per event id however often the event is delivered. An organiser without an active endpoint
// for the type costs one cached lookup; a rehearsal (simulated) order, decided from the order row
// itself, never goes out; an endpoint with MaxPending deliveries waiting gets no more.
func (s *Service) Handle(ctx context.Context, e outbox.Envelope) error {
	ok := false
	for _, t := range EventTypes {
		if e.Type == t {
			ok = true
		}
	}
	if !ok || e.OrganiserID == "" {
		return nil
	}
	if _, err := uuid.Parse(e.ID); err != nil {
		return nil
	}
	types, err := s.activeTypes(ctx, e.OrganiserID)
	if err != nil {
		return err
	}
	if !types[e.Type] {
		return nil
	}
	var p struct {
		OrderID   string `json:"orderId"`
		Simulated bool   `json:"simulated"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	if p.Simulated {
		return nil
	}
	body, _ := json.Marshal(Body{ID: e.ID, Type: e.Type, CreatedAt: e.OccurredAt.UTC(), OrganiserID: e.OrganiserID, Data: e.Payload})
	if len(body) > MaxPayload {
		return nil
	}
	return db.WithTx(ctx, s.Pool, db.RoleCore, e.OrganiserID, func(tx pgx.Tx) error {
		if _, err := uuid.Parse(p.OrderID); err == nil {
			var rehearsal bool
			if err := tx.QueryRow(ctx, `select rehearsal from sales.orders where id = $1`, p.OrderID).Scan(&rehearsal); err == nil && rehearsal {
				return nil
			}
		}
		var dropped int
		if err := tx.QueryRow(ctx, `select count(*) from sales.webhook_endpoints w where w.state = 'active' and $1 = any(w.event_types) and w.pending_count >= $2`, e.Type, MaxPending).Scan(&dropped); err != nil {
			return err
		}
		if dropped > 0 {
			overCap.Add(int64(dropped))
		}
		_, err := tx.Exec(ctx, `with ins as (
				insert into sales.webhook_deliveries (organiser_id, endpoint_id, event_id, event_type, payload)
				select $1, w.id, $2, $3, $4 from sales.webhook_endpoints w where w.state = 'active' and $3 = any(w.event_types) and w.pending_count < $5
				on conflict (organiser_id, endpoint_id, event_id) do nothing returning endpoint_id)
			update sales.webhook_endpoints w set pending_count = pending_count + 1 from ins where w.id = ins.endpoint_id`, e.OrganiserID, e.ID, e.Type, body, MaxPending)
		return err
	})
}

type due struct{ org, id string }

// dueNow claims nothing: it lists deliveries due now, fair across endpoints and organisers.
func (s *Service) dueNow(ctx context.Context, limit int) ([]due, error) {
	var items []due
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select organiser_id::text, delivery_id::text from sales.webhook_due($1, $2)`, limit, PerEndpoint)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.org, &d.id); err != nil {
				return err
			}
			items = append(items, d)
		}
		return rows.Err()
	})
	return items, err
}

// RunOnce sends the deliveries due now and waits for them (tests and one-off runs; Run is the
// worker's continuous pool). It returns how many attempts it made.
func (s *Service) RunOnce(ctx context.Context) (int, error) {
	items, err := s.dueNow(ctx, 20)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	var n atomic.Int64
	for _, it := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(it due) {
			defer func() { <-sem; wg.Done() }()
			if ran, err := s.attempt(ctx, it.org, it.id); err != nil {
				if s.Log != nil {
					s.Log.Warn("webhook attempt", "error", err.Error())
				}
			} else if ran {
				n.Add(1)
			}
		}(it)
	}
	wg.Wait()
	return int(n.Load()), nil
}

// Run is the worker's sender: a continuous pool of Workers attempts with no barrier between
// rounds; the dispatcher asks for due deliveries whenever a worker is free (every interval when
// idle), never more than PerEndpoint in flight for one endpoint (the claim lease keeps two senders
// from one delivery).
func (s *Service) Run(ctx context.Context, every time.Duration) {
	sem := make(chan struct{}, Workers)
	var mu sync.Mutex
	inflight := map[string]bool{}
	t := time.NewTicker(every)
	defer t.Stop()
	for ctx.Err() == nil {
		free := Workers - len(sem)
		started := 0
		if free > 0 {
			items, err := s.dueNow(ctx, free*2)
			if err != nil && ctx.Err() == nil && s.Log != nil {
				s.Log.Warn("webhook sender", "error", err.Error())
			}
			for _, it := range items {
				mu.Lock()
				busy := inflight[it.id]
				if !busy {
					inflight[it.id] = true
				}
				mu.Unlock()
				if busy {
					continue
				}
				select {
				case sem <- struct{}{}:
				default:
					mu.Lock()
					delete(inflight, it.id)
					mu.Unlock()
					continue
				}
				started++
				go func(it due) {
					defer func() {
						mu.Lock()
						delete(inflight, it.id)
						mu.Unlock()
						<-sem
					}()
					if _, err := s.attempt(ctx, it.org, it.id); err != nil && s.Log != nil {
						s.Log.Warn("webhook attempt", "error", err.Error())
					}
				}(it)
			}
		}
		if started > 0 && len(sem) < Workers {
			// More may be due: ask again soon without waiting a full interval.
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

type claimed struct {
	endpoint, url, eventID, eventType string
	payload                           []byte
	attempts                          int
	secret, prev                      []byte
	prevUntil                         *time.Time
}

// attempt claims one delivery (a 30-second lease on next_at, so two senders never send it at
// once), sends it and records the outcome.
func (s *Service) attempt(ctx context.Context, org, id string) (bool, error) {
	var c claimed
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `with d as (
				update sales.webhook_deliveries set next_at = now() + interval '30 seconds'
				where id = $1 and state = 'pending' and next_at <= now() returning endpoint_id, event_id, event_type, payload, attempts)
			select d.endpoint_id::text, e.url, d.event_id::text, d.event_type, d.payload, d.attempts, e.secret_ct, e.prev_secret_ct, e.prev_valid_until
			from d join sales.webhook_endpoints e on e.id = d.endpoint_id and e.state = 'active'`, id).
			Scan(&c.endpoint, &c.url, &c.eventID, &c.eventType, &c.payload, &c.attempts, &c.secret, &c.prev, &c.prevUntil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := s.open(org, c.endpoint, c.secret)
	if err != nil {
		return false, err
	}
	sigs := []string{}
	ts := s.now().Unix()
	sigs = append(sigs, "v1="+Sign(string(secret), ts, c.payload))
	if c.prev != nil && c.prevUntil != nil && c.prevUntil.After(s.now()) {
		if p, err := s.open(org, c.endpoint, c.prev); err == nil {
			sigs = append(sigs, "v1="+Sign(string(p), ts, c.payload))
		}
	}
	start := time.Now()
	status, sendErr := s.send(ctx, c.url, c.eventID, ts, strings.Join(sigs, ","), c.payload)
	entry := Attempt{At: s.now().UTC(), Status: status, Ms: time.Since(start).Milliseconds()}
	if sendErr != nil {
		entry.Error = sendErr.Error()
		if len(entry.Error) > 200 {
			entry.Error = entry.Error[:200]
		}
	}
	ok := sendErr == nil && status >= 200 && status < 300
	deliveriesSent.Inc()
	disabled := false
	defer func() {
		if disabled {
			s.touched(context.WithoutCancel(ctx), org)
		}
	}()
	return true, db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		ej, _ := json.Marshal(entry)
		att := c.attempts + 1
		var lastErr *string
		if entry.Error != "" {
			lastErr = &entry.Error
		}
		var st *int
		if status != 0 {
			st = &status
		}
		logExpr := `(select coalesce(jsonb_agg(x order by n), '[]'::jsonb) from (select x, n from jsonb_array_elements(log || jsonb_build_array($3::jsonb)) with ordinality t(x, n) order by n desc limit ` + strconv.Itoa(LogEntries) + `) y)`
		if ok {
			deliveriesOK.Inc()
			if _, err := tx.Exec(ctx, `update sales.webhook_deliveries set state = 'delivered', attempts = $2, log = `+logExpr+`, last_status = $4, last_error = null, delivered_at = now() where id = $1`, id, att, ej, st); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `update sales.webhook_endpoints set consecutive_failures = 0, pending_count = greatest(pending_count - 1, 0) where id = $1`, c.endpoint)
			if err != nil {
				return err
			}
		} else {
			state, next := "pending", s.now()
			if att >= MaxAttempts {
				state = "failed"
				deliveriesFailed.Inc()
				if _, err := tx.Exec(ctx, `update sales.webhook_endpoints set pending_count = greatest(pending_count - 1, 0) where id = $1`, c.endpoint); err != nil {
					return err
				}
			} else {
				wait := Backoff[att-1]
				f := 0.8 + 0.4*mrand.Float64()
				if s.Jitter != nil {
					f = s.Jitter()
				}
				next = next.Add(time.Duration(float64(wait) * f))
			}
			if _, err := tx.Exec(ctx, `update sales.webhook_deliveries set state = $5, attempts = $2, log = `+logExpr+`, last_status = $4, last_error = $6, next_at = $7 where id = $1`,
				id, att, ej, st, state, lastErr, next); err != nil {
				return err
			}
			var fails int
			if err := tx.QueryRow(ctx, `update sales.webhook_endpoints set consecutive_failures = consecutive_failures + 1 where id = $1 returning consecutive_failures`, c.endpoint).Scan(&fails); err != nil {
				return err
			}
			if fails >= DisableAfter {
				tag, err := tx.Exec(ctx, `update sales.webhook_endpoints set state = 'disabled', disabled_reason = $2 where id = $1 and state = 'active'`, c.endpoint,
					fmt.Sprintf("%d failed attempts in a row", DisableAfter))
				if err != nil {
					return err
				}
				if tag.RowsAffected() > 0 {
					if err := parkTx(ctx, tx, c.endpoint, true); err != nil {
						return err
					}
					endpointsOff.Inc()
					disabled = true
					if s.Log != nil {
						s.Log.Warn("webhook endpoint disabled after failures", "organiser", org, "endpoint", c.endpoint, "failures", fails)
					}
				}
			}
		}
		// The endpoint's log stays bounded.
		_, err := tx.Exec(ctx, `delete from sales.webhook_deliveries where endpoint_id = $1 and state <> 'pending' and id not in (
			select id from sales.webhook_deliveries where endpoint_id = $1 order by created_at desc limit `+strconv.Itoa(DeliveriesKept)+`)`, c.endpoint)
		return err
	})
}

// send posts one signed attempt; the address is checked again (scheme, DNS, IPs) first.
func (s *Service) send(ctx context.Context, rawURL, eventID string, ts int64, sig string, body []byte) (int, error) {
	u, err := s.Policy.Parse(rawURL)
	if err != nil {
		targetsRefused.Inc()
		return 0, errors.New(shortErr(err))
	}
	if err := s.Policy.CheckURL(ctx, u); err != nil {
		targetsRefused.Inc()
		return 0, errors.New(shortErr(err))
	}
	rctx, cancel := context.WithTimeout(ctx, AttemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "EPS-Webhooks/1")
	req.Header.Set("EPS-Webhook-Id", eventID)
	req.Header.Set("EPS-Webhook-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("EPS-Signature", sig)
	res, err := s.httpClient().Do(req)
	if err != nil {
		return 0, errors.New(shortErr(err))
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, MaxResponseRead))
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return res.StatusCode, errors.New("redirect not followed")
	}
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("answered %d", res.StatusCode)
	}
	return res.StatusCode, nil
}

// shortErr is the generic class of a failed attempt the delivery log shows (step 10 review: never
// the receiver's own text or internal addresses).
func shortErr(err error) string {
	m := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(m, "Client.Timeout") || strings.Contains(m, "deadline exceeded") || strings.Contains(m, "timeout"):
		return "timed out after 5 s"
	case errors.Is(err, ErrPrivate) || errors.Is(err, ErrScheme) || errors.Is(err, ErrPort) || errors.Is(err, ErrAddress):
		return "address refused"
	case errors.Is(err, ErrResolve) || strings.Contains(m, "no such host"):
		return "host name does not resolve"
	case strings.Contains(m, "connection refused"):
		return "connection refused"
	case strings.Contains(m, "tls") || strings.Contains(m, "x509") || strings.Contains(m, "certificate"):
		return "TLS error"
	}
	return "network error"
}

// Sink is the built-in demo receiver (sample organisers only): it checks the signature with the
// organiser's endpoint secrets whose address is the sink, the timestamp and the id, and records
// the receipt (the last 50 per endpoint). It answers 200 for a verified delivery, 401 otherwise.
func (s *Service) Sink(ctx context.Context, org, path string, h http.Header, body []byte) (bool, error) {
	if _, err := uuid.Parse(org); err != nil {
		return false, nil
	}
	var sample bool
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select is_sample from control.organisers where id = $1`, org).Scan(&sample)
	})
	if err != nil || !sample {
		return false, nil
	}
	var in Body
	if json.Unmarshal(body, &in) != nil || in.ID != h.Get("EPS-Webhook-Id") || in.OrganiserID != org {
		return false, nil
	}
	verified := false
	matched := ""
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id::text, url, secret_ct, prev_secret_ct, prev_valid_until from sales.webhook_endpoints`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, u string
			var ct, prev []byte
			var until *time.Time
			if err := rows.Scan(&id, &u, &ct, &prev, &until); err != nil {
				return err
			}
			if !strings.HasSuffix(strings.TrimRight(u, "/"), path) {
				continue
			}
			if matched == "" {
				matched = id
			}
			secs := [][]byte{ct}
			if prev != nil && until != nil && until.After(s.now()) {
				secs = append(secs, prev)
			}
			for _, sc := range secs {
				if p, err := s.open(org, id, sc); err == nil && Verify(string(p), h.Get("EPS-Signature"), h.Get("EPS-Webhook-Timestamp"), body, s.now()) {
					verified, matched = true, id
				}
			}
		}
		return rows.Err()
	})
	if err != nil || matched == "" {
		return false, err
	}
	if !verified {
		sinkUnverified.Inc() // counted, never stored
		return false, nil
	}
	evType := in.Type
	if len(evType) > 64 {
		evType = evType[:64]
	}
	evID := in.ID
	if len(evID) > 64 {
		evID = evID[:64]
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into sales.webhook_sink_receipts (organiser_id, endpoint_id, event_id, event_type, verified) values ($1, $2, $3, $4, $5)`,
			org, matched, evID, evType, verified); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `delete from sales.webhook_sink_receipts where endpoint_id = $1 and id not in (
			select id from sales.webhook_sink_receipts where endpoint_id = $1 order by received_at desc limit `+strconv.Itoa(SinkKept)+`)`, matched)
		return err
	})
	return verified, err
}
