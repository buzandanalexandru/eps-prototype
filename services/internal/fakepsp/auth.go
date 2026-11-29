package fakepsp

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/httpx"
)

// Pre-authorisations (step 9, the waitlist): authorise an amount without taking it, capture up
// to it later, void it. Simulated: no card data; the test outcome is chosen on EPS's page
// ("approve", "decline", or "capture_fails": authorises, then fails at capture, like a card that
// ran out of funds meanwhile). The merchant's knobs (outage, latency, failure and decline rates)
// apply as to charges.

// Authorisation states.
const (
	Authorised  = "authorised"
	Captured    = "captured"
	Voided      = "voided"
	AuthExpired = "expired"
)

// MaxAuthLife is the longest a pre-authorisation holds (real cards: about 7 days).
const MaxAuthLife = 7 * 24 * time.Hour

// Authorisation is a simulated pre-authorisation.
type Authorisation struct {
	ID             string    `json:"authorisation_id"`
	Provider       string    `json:"provider"`
	Merchant       string    `json:"merchant"`
	AmountMinor    int64     `json:"amount_minor"`
	Currency       string    `json:"currency"`
	IdempotencyKey string    `json:"idempotency_key"`
	Status         string    `json:"status"` // authorised | declined | captured | voided | expired | refunded
	DeclineReason  string    `json:"decline_reason,omitempty"`
	ExpiresAt      time.Time `json:"expires_at"`
	CapturedMinor  int64     `json:"captured_minor,omitempty"`
	CaptureKey     string    `json:"capture_key,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type storedAuth struct {
	Authorisation
	FailCapture bool `json:"fail_capture"`
}

// authMu serialises authorisation changes within one provider process (each simulated provider
// runs as one replica; a real PSP is the swap).
var authMu sync.Mutex

func (p *Provider) authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/authorisations", p.api(p.authorise))
	mux.HandleFunc("GET /v1/authorisations/{id}", p.api(p.getAuth))
	mux.HandleFunc("POST /v1/authorisations/{id}/capture", p.api(p.capture))
	mux.HandleFunc("POST /v1/authorisations/{id}/void", p.api(p.void))
	mux.HandleFunc("POST /v1/authorisations/{id}/refund", p.api(p.refundCapture))
}

func (p *Provider) loadAuth(ctx context.Context, id string) (*storedAuth, error) {
	var a storedAuth
	ok, err := p.get(ctx, p.key("auth", id), &a)
	if err != nil || !ok {
		return nil, err
	}
	if a.Status == Authorised && !p.now().Before(a.ExpiresAt) {
		a.Status = AuthExpired
	}
	return &a, nil
}

func (p *Provider) saveAuth(ctx context.Context, a *storedAuth) error {
	return p.put(ctx, p.key("auth", a.ID), a, keep+MaxAuthLife)
}

func (p *Provider) authorise(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Merchant       string `json:"merchant"`
		AmountMinor    int64  `json:"amount_minor"`
		Currency       string `json:"currency"`
		IdempotencyKey string `json:"idempotency_key"`
		Outcome        string `json:"outcome"`
		ExpiresInSecs  int64  `json:"expires_in_seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if req.Merchant == "" || len(req.Merchant) > 64 || !keyPattern.MatchString(req.IdempotencyKey) || req.AmountMinor <= 0 || req.AmountMinor > 100_000_000 ||
		(req.Currency != "RON" && req.Currency != "EUR") || req.ExpiresInSecs < 60 || req.ExpiresInSecs > int64(MaxAuthLife/time.Second) {
		writeErr(w, http.StatusBadRequest, "invalid_request")
		return
	}
	switch req.Outcome {
	case "approve", "decline", "capture_fails":
	default:
		writeErr(w, http.StatusBadRequest, "invalid_outcome")
		return
	}
	k, ok := p.gate(w, r, req.Merchant)
	if !ok {
		return
	}
	ctx := r.Context()
	authMu.Lock()
	defer authMu.Unlock()
	var id string
	if found, err := p.get(ctx, p.key("auth-idem", req.IdempotencyKey), &id); err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	} else if found {
		a, err := p.loadAuth(ctx, id)
		if err != nil || a == nil {
			writeErr(w, http.StatusInternalServerError, "store")
			return
		}
		if a.AmountMinor != req.AmountMinor || a.Merchant != req.Merchant {
			writeErr(w, http.StatusConflict, "idempotency_key_reused")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
		return
	}
	if roll(k.FailureRate) {
		writeErr(w, http.StatusServiceUnavailable, "provider_unavailable")
		return
	}
	now := p.now().UTC()
	a := &storedAuth{Authorisation: Authorisation{ID: randID("au_", 24), Provider: p.ID, Merchant: req.Merchant, AmountMinor: req.AmountMinor, Currency: req.Currency,
		IdempotencyKey: req.IdempotencyKey, Status: Authorised, ExpiresAt: now.Add(time.Duration(req.ExpiresInSecs) * time.Second), CreatedAt: now},
		FailCapture: req.Outcome == "capture_fails"}
	if req.Outcome == "decline" || roll(k.DeclineRate) {
		a.Status, a.DeclineReason = Declined, "insufficient_funds"
	}
	if err := p.saveAuth(ctx, a); err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	if err := p.put(ctx, p.key("auth-idem", req.IdempotencyKey), a.ID, keep+MaxAuthLife); err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	p.stat("authorisations")
	httpx.WriteJSON(w, http.StatusCreated, a.Authorisation)
}

// authGate applies the authorisation's merchant knobs before the store lock is taken (an outage
// that hangs never holds the lock); an unknown authorisation goes on to its 404.
func (p *Provider) authGate(w http.ResponseWriter, r *http.Request) bool {
	a, err := p.loadAuth(r.Context(), r.PathValue("id"))
	if err != nil || a == nil {
		return true
	}
	_, ok := p.gate(w, r, a.Merchant)
	return ok
}

func (p *Provider) getAuth(w http.ResponseWriter, r *http.Request) {
	a, err := p.loadAuth(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	if a == nil {
		writeErr(w, http.StatusNotFound, "no_such_authorisation")
		return
	}
	// Review 26: the merchant's outage, latency and failure knobs apply to every call on an
	// authorisation (lookups, voids and refunds too), as to charges.
	if _, ok := p.gate(w, r, a.Merchant); !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
}

// capture takes up to the authorised amount, once: a repeat with the same key returns the capture,
// another key after a capture is refused. Expired, voided or declined authorisations are refused.
func (p *Provider) capture(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AmountMinor    int64  `json:"amount_minor"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || !keyPattern.MatchString(body.IdempotencyKey) || body.AmountMinor <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx := r.Context()
	if !p.authGate(w, r) {
		return
	}
	authMu.Lock()
	defer authMu.Unlock()
	a, err := p.loadAuth(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	if a == nil {
		writeErr(w, http.StatusNotFound, "no_such_authorisation")
		return
	}
	switch {
	case a.Status == Captured && a.CaptureKey == body.IdempotencyKey:
		httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
		return
	case a.Status != Authorised:
		writeErr(w, http.StatusConflict, "not_capturable_"+a.Status)
		return
	case body.AmountMinor > a.AmountMinor:
		writeErr(w, http.StatusConflict, "over_authorised_amount")
		return
	case a.FailCapture:
		a.Status, a.DeclineReason = Declined, "insufficient_funds_at_capture"
		_ = p.saveAuth(ctx, a)
		writeErr(w, http.StatusPaymentRequired, "capture_declined")
		return
	}
	a.Status, a.CapturedMinor, a.CaptureKey = Captured, body.AmountMinor, body.IdempotencyKey
	if err := p.saveAuth(ctx, a); err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	p.stat("captures")
	countCharge(p.ID, "captured")
	httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
}

func (p *Provider) void(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !p.authGate(w, r) {
		return
	}
	authMu.Lock()
	defer authMu.Unlock()
	a, err := p.loadAuth(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	if a == nil {
		writeErr(w, http.StatusNotFound, "no_such_authorisation")
		return
	}
	if a.Status == Captured {
		writeErr(w, http.StatusConflict, "already_captured")
		return
	}
	if a.Status == Authorised || a.Status == AuthExpired {
		a.Status = Voided
		if err := p.saveAuth(ctx, a); err != nil {
			writeErr(w, http.StatusInternalServerError, "store")
			return
		}
		p.stat("voids")
	}
	httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
}

func (p *Provider) refundCapture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !p.authGate(w, r) {
		return
	}
	authMu.Lock()
	defer authMu.Unlock()
	a, err := p.loadAuth(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "store")
		return
	}
	if a == nil {
		writeErr(w, http.StatusNotFound, "no_such_authorisation")
		return
	}
	switch a.Status {
	case Refunded:
	case Captured:
		a.Status = Refunded
		if err := p.saveAuth(ctx, a); err != nil {
			writeErr(w, http.StatusInternalServerError, "store")
			return
		}
		p.stat("refunds")
	default:
		writeErr(w, http.StatusConflict, "not_refundable")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, a.Authorisation)
}
