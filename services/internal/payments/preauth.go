package payments

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Authorisation is a provider's view of a pre-authorisation (step 9, the waitlist): simulated, no
// card data.
type Authorisation struct {
	ID            string    `json:"authorisation_id"`
	Provider      string    `json:"provider"`
	Merchant      string    `json:"merchant"`
	AmountMinor   int64     `json:"amount_minor"`
	Currency      string    `json:"currency"`
	Status        string    `json:"status"` // authorised | declined | captured | voided | expired | refunded
	DeclineReason string    `json:"decline_reason,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
	CapturedMinor int64     `json:"captured_minor,omitempty"`
}

// AuthRequest asks for a pre-authorisation; Outcome is the simulated card's answer (approve,
// decline or capture_fails).
type AuthRequest struct {
	Merchant       string `json:"merchant"`
	AmountMinor    int64  `json:"amount_minor"`
	Currency       string `json:"currency"`
	IdempotencyKey string `json:"idempotency_key"`
	Outcome        string `json:"outcome"`
	ExpiresInSecs  int64  `json:"expires_in_seconds"`
}

// Authoriser is a provider that can pre-authorise, capture and void (the simulated providers).
type Authoriser interface {
	Authorise(ctx context.Context, r AuthRequest) (Authorisation, error)
	GetAuthorisation(ctx context.Context, id string) (Authorisation, error)
	Capture(ctx context.Context, id string, amount int64, key string) (Authorisation, error)
	Void(ctx context.Context, id string) (Authorisation, error)
	RefundCapture(ctx context.Context, id string) (Authorisation, error)
}

func (p *HTTPProvider) Authorise(ctx context.Context, r AuthRequest) (Authorisation, error) {
	var a Authorisation
	err := p.call(ctx, http.MethodPost, "/v1/authorisations", r, &a)
	return a, err
}

func (p *HTTPProvider) GetAuthorisation(ctx context.Context, id string) (Authorisation, error) {
	var a Authorisation
	err := p.call(ctx, http.MethodGet, "/v1/authorisations/"+url.PathEscape(id), nil, &a)
	return a, err
}

func (p *HTTPProvider) Capture(ctx context.Context, id string, amount int64, key string) (Authorisation, error) {
	var a Authorisation
	err := p.call(ctx, http.MethodPost, "/v1/authorisations/"+url.PathEscape(id)+"/capture", map[string]any{"amount_minor": amount, "idempotency_key": key}, &a)
	return a, err
}

func (p *HTTPProvider) Void(ctx context.Context, id string) (Authorisation, error) {
	var a Authorisation
	err := p.call(ctx, http.MethodPost, "/v1/authorisations/"+url.PathEscape(id)+"/void", map[string]any{}, &a)
	return a, err
}

func (p *HTTPProvider) RefundCapture(ctx context.Context, id string) (Authorisation, error) {
	var a Authorisation
	err := p.call(ctx, http.MethodPost, "/v1/authorisations/"+url.PathEscape(id)+"/refund", map[string]any{}, &a)
	return a, err
}
