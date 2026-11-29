package coreapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/api"
	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/auth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/httpx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/webhooks"
)

// Growth holds step 10's services: codes, promoters, the sales summary and payouts, the audience
// and webhooks. Nil in contract tests without a database: every operation then answers 503.
type Growth struct {
	Svc      *growth.Service
	Guard    *growth.Guard
	Webhooks *webhooks.Service
}

func (r raw) VisitCheckPromoCodeResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r raw) VisitGetSalesSummaryResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitListPayoutsResponse(w http.ResponseWriter) error              { return r.write(w) }
func (r raw) VisitListPromotersResponse(w http.ResponseWriter) error            { return r.write(w) }
func (r raw) VisitCreatePromoterResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r raw) VisitCreatePromoCodeResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitDisablePromoCodeResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitCreatePromoLinkResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitMarkPromoterPaidResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitCreatePromoterStatsLinkResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r raw) VisitRevokePromoterStatsLinkResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r raw) VisitGetPromoterStatsResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitListAudienceResponse(w http.ResponseWriter) error             { return r.write(w) }
func (r raw) VisitListAudienceExportsResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitExportAudienceResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r raw) VisitListWebhooksResponse(w http.ResponseWriter) error             { return r.write(w) }
func (r raw) VisitCreateWebhookResponse(w http.ResponseWriter) error            { return r.write(w) }
func (r raw) VisitDeleteWebhookResponse(w http.ResponseWriter) error            { return r.write(w) }
func (r raw) VisitRotateWebhookSecretResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitSetWebhookStateResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitTestWebhookResponse(w http.ResponseWriter) error              { return r.write(w) }
func (r raw) VisitRedeliverWebhookResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitWithdrawMarketingConsentResponse(w http.ResponseWriter) error { return r.write(w) }

func (s *Server) WithdrawMarketingConsent(ctx context.Context, _ api.WithdrawMarketingConsentRequestObject) (api.WithdrawMarketingConsentResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	c, ok := auth.FromContext(ctx)
	if !ok || c.Kind != auth.KindFan || strings.HasPrefix(c.Subject, "guest:") {
		return problemRaw(ctx, apperr.New(http.StatusUnauthorized, apperr.SignInRequired, "Sign in to withdraw your consent.", false)), nil
	}
	n, err := s.Growth.Svc.WithdrawMarketing(ctx, c.Subject, c.Email)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"organisers": n}), nil
}

func (s *Server) growthReady(ctx context.Context) (raw, bool) {
	if s.Growth == nil || s.Growth.Svc == nil {
		return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "Growth features are not configured.", true)), false
	}
	return raw{}, true
}

func (s *Server) webhooksReady(ctx context.Context) (raw, bool) {
	if s.Growth == nil || s.Growth.Webhooks == nil {
		return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "Webhooks are not configured.", true)), false
	}
	return raw{}, true
}

// codeRateLimited is the answer once a client, session or event is over the code-guessing limit.
func codeRateLimited(ctx context.Context) raw {
	return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.CodeRate, "Too many wrong codes. Wait a few minutes.", true).With("retryAfter", 600))
}

func gNotFound(ctx context.Context) raw {
	return problemRaw(ctx, apperr.New(http.StatusNotFound, "not_found", "Not found.", false))
}

// orgEvent is the common start of an organiser's event operation.
func (s *Server) orgEvent(ctx context.Context, eventID string, roles ...string) (string, string, raw, bool) {
	if r, ok := s.growthReady(ctx); !ok {
		return "", "", r, false
	}
	org, r, ok := organiserRole(ctx, roles...)
	if !ok {
		return "", "", r, false
	}
	cur, err := s.Growth.Svc.EventCurrency(ctx, org, eventID)
	if err != nil {
		return "", "", gNotFound(ctx), false
	}
	return org, cur, raw{}, true
}

func subOf(ctx context.Context) (string, string) {
	c, _ := auth.FromContext(ctx)
	return c.Subject, c.Role
}

func (s *Server) CheckPromoCode(ctx context.Context, req api.CheckPromoCodeRequestObject) (api.CheckPromoCodeResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	session := ""
	if req.Params.XEPSSession != nil {
		session = *req.Params.XEPSSession
	}
	attempt, ok := s.Growth.Guard.Begin(ctx, clientKey(ctx), session, req.Body.EventId.String())
	if !ok {
		return codeRateLimited(ctx), nil
	}
	if s.Snapshots == nil {
		attempt.Settle(ctx, false)
		return unavailable(ctx), nil
	}
	live, err := s.Snapshots.Load(ctx, req.Body.EventId.String())
	if errors.Is(err, snapshot.ErrNotFound) {
		attempt.Settle(ctx, false)
		return problemRaw(ctx, apperr.New(http.StatusNotFound, apperr.EventOffSale, "This event is not on sale.", false)), nil
	}
	if err != nil {
		attempt.Settle(ctx, false)
		return s.fail(ctx, err), nil
	}
	out, err := s.Growth.Svc.Check(ctx, live, req.Body.Code)
	attempt.Settle(ctx, err != nil && growth.Guess(err))
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(out), nil
}

func (s *Server) GetSalesSummary(ctx context.Context, req api.GetSalesSummaryRequestObject) (api.GetSalesSummaryResponseObject, error) {
	org, cur, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin", "finance", "staff")
	if !ok {
		return r, nil
	}
	sim := req.Params.Simulated != nil && *req.Params.Simulated
	lb := req.Params.View != nil && string(*req.Params.View) == "leaderboard"
	out, err := s.Growth.Svc.SummaryView(ctx, org, req.EventId.String(), cur, sim, lb)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(out), nil
}

func (s *Server) ListPayouts(ctx context.Context, _ api.ListPayoutsRequestObject) (api.ListPayoutsResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin", "finance")
	if !ok {
		return r, nil
	}
	out, err := s.Growth.Svc.Payouts(ctx, org)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"payouts": out, "simulated": true}), nil
}

func (s *Server) ListPromoters(ctx context.Context, req api.ListPromotersRequestObject) (api.ListPromotersResponseObject, error) {
	// Staff never see the codes (step 10 review).
	org, cur, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin", "finance")
	if !ok {
		return r, nil
	}
	ps, codes, err := s.Growth.Svc.Promoters(ctx, org, req.EventId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"promoters": ps, "codes": codes, "currency": cur}), nil
}

func (s *Server) CreatePromoter(ctx context.Context, req api.CreatePromoterRequestObject) (api.CreatePromoterResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	id, err := s.Growth.Svc.CreatePromoter(ctx, org, req.EventId.String(), growth.NewPromoter{Name: req.Body.Name, Kind: string(req.Body.Kind), CommissionBps: req.Body.CommissionBps})
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: map[string]any{"id": id}}, nil
}

func (s *Server) CreatePromoCode(ctx context.Context, req api.CreatePromoCodeRequestObject) (api.CreatePromoCodeResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	b := req.Body
	in := growth.NewCode{Code: b.Code, Kind: string(b.Kind), PercentBps: b.PercentBps, AmountMinor: b.AmountMinor, Shop: b.Shop, MaxUses: b.MaxUses, StartsAt: b.StartsAt, EndsAt: b.EndsAt}
	if b.PromoterId != nil {
		p := b.PromoterId.String()
		in.PromoterID = &p
	}
	if b.ProductIds != nil {
		for _, id := range *b.ProductIds {
			in.ProductIDs = append(in.ProductIDs, id.String())
		}
	}
	if b.UnlockProductIds != nil {
		for _, id := range *b.UnlockProductIds {
			in.UnlockProducts = append(in.UnlockProducts, id.String())
		}
	}
	id, err := s.Growth.Svc.CreateCode(ctx, org, req.EventId.String(), in)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: map[string]any{"id": id}}, nil
}

func (s *Server) DisablePromoCode(ctx context.Context, req api.DisablePromoCodeRequestObject) (api.DisablePromoCodeResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	if err := s.Growth.Svc.DisableCode(ctx, org, req.EventId.String(), req.CodeId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"disabled": true}), nil
}

func (s *Server) CreatePromoLink(ctx context.Context, req api.CreatePromoLinkRequestObject) (api.CreatePromoLinkResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	var shop *string
	if req.Body != nil && req.Body.Shop != nil && *req.Body.Shop != "" {
		shop = req.Body.Shop
	}
	l, err := s.Growth.Svc.CreateLink(ctx, org, req.EventId.String(), req.PromoterId.String(), shop)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: l}, nil
}

func (s *Server) MarkPromoterPaid(ctx context.Context, req api.MarkPromoterPaidRequestObject) (api.MarkPromoterPaidResponseObject, error) {
	org, cur, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin", "finance")
	if !ok {
		return r, nil
	}
	sub, _ := subOf(ctx)
	amount, err := s.Growth.Svc.MarkPaid(ctx, org, req.EventId.String(), req.PromoterId.String(), cur, sub)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"amountMinor": amount, "currency": cur, "simulated": true}), nil
}

func (s *Server) CreatePromoterStatsLink(ctx context.Context, req api.CreatePromoterStatsLinkRequestObject) (api.CreatePromoterStatsLinkResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	tok, err := s.Growth.Svc.StatsLink(ctx, org, req.EventId.String(), req.PromoterId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"token": tok}), nil
}

func (s *Server) RevokePromoterStatsLink(ctx context.Context, req api.RevokePromoterStatsLinkRequestObject) (api.RevokePromoterStatsLinkResponseObject, error) {
	org, _, r, ok := s.orgEvent(ctx, req.EventId.String(), "owner", "admin")
	if !ok {
		return r, nil
	}
	if err := s.Growth.Svc.RevokeStatsLink(ctx, org, req.EventId.String(), req.PromoterId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"revoked": true}), nil
}

func (s *Server) GetPromoterStats(ctx context.Context, req api.GetPromoterStatsRequestObject) (api.GetPromoterStatsResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	st, err := s.Growth.Svc.StatsByLink(ctx, req.StatsToken)
	if errors.Is(err, growth.ErrLinkRevoked) {
		return gNotFound(ctx), nil
	}
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(st), nil
}

func (s *Server) ListAudience(ctx context.Context, req api.ListAudienceRequestObject) (api.ListAudienceResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	scope := growth.ScopeConsenting
	if req.Params.Scope != nil {
		scope = string(*req.Params.Scope)
	}
	// Every buyer (consenting or not) is the owner's view only (step 10 review).
	if _, role := subOf(ctx); scope == growth.ScopeAll && role != "owner" {
		return problemRaw(ctx, apperr.New(http.StatusForbidden, "forbidden", "Only the owner sees every buyer.", false)), nil
	}
	after := ""
	if req.Params.After != nil {
		after = *req.Params.After
	}
	page, err := s.Growth.Svc.Audience(ctx, org, scope, after, 100)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(page), nil
}

func (s *Server) ListAudienceExports(ctx context.Context, _ api.ListAudienceExportsRequestObject) (api.ListAudienceExportsResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	ex, err := s.Growth.Svc.Exports(ctx, org)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"exports": ex}), nil
}

func (s *Server) ExportAudience(ctx context.Context, req api.ExportAudienceRequestObject) (api.ExportAudienceResponseObject, error) {
	if r, ok := s.growthReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	sub, role := subOf(ctx)
	after := ""
	if req.Body.After != nil {
		after = *req.Body.After
	}
	page, err := s.Growth.Svc.ExportPage(ctx, org, sub, role, string(req.Body.Scope), after, req.Body.Page)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(page), nil
}

func (s *Server) ListWebhooks(ctx context.Context, _ api.ListWebhooksRequestObject) (api.ListWebhooksResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	list, err := s.Growth.Webhooks.List(ctx, org)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"endpoints": list, "eventTypes": webhooks.EventTypes}), nil
}

func (s *Server) CreateWebhook(ctx context.Context, req api.CreateWebhookRequestObject) (api.CreateWebhookResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	types := make([]string, 0, len(req.Body.EventTypes))
	for _, t := range req.Body.EventTypes {
		types = append(types, string(t))
	}
	e, secret, err := s.Growth.Webhooks.Create(ctx, org, req.Body.Url, types)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: map[string]any{"endpoint": e, "secret": secret}}, nil
}

func (s *Server) DeleteWebhook(ctx context.Context, req api.DeleteWebhookRequestObject) (api.DeleteWebhookResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if err := s.Growth.Webhooks.Delete(ctx, org, req.EndpointId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"deleted": true}), nil
}

func (s *Server) RotateWebhookSecret(ctx context.Context, req api.RotateWebhookSecretRequestObject) (api.RotateWebhookSecretResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	secret, err := s.Growth.Webhooks.Rotate(ctx, org, req.EndpointId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"secret": secret}), nil
}

func (s *Server) SetWebhookState(ctx context.Context, req api.SetWebhookStateRequestObject) (api.SetWebhookStateResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if err := s.Growth.Webhooks.SetState(ctx, org, req.EndpointId.String(), req.Body.Active); err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"active": req.Body.Active}), nil
}

func (s *Server) TestWebhook(ctx context.Context, req api.TestWebhookRequestObject) (api.TestWebhookResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	id, err := s.Growth.Webhooks.Test(ctx, org, req.EndpointId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"deliveryId": id}), nil
}

func (s *Server) RedeliverWebhook(ctx context.Context, req api.RedeliverWebhookRequestObject) (api.RedeliverWebhookResponseObject, error) {
	if r, ok := s.webhooksReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if err := s.Growth.Webhooks.Redeliver(ctx, org, req.DeliveryId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"queued": true}), nil
}

// SinkHandler is the built-in demo receiver, outside the contract (it verifies the raw body's
// signature): POST /v1/public/webhook-sink/{organiserId}.
func SinkHandler(w *webhooks.Service) http.HandlerFunc {
	lim := &sinkLimiter{per: map[string]*sinkWindow{}}
	return func(rw http.ResponseWriter, r *http.Request) {
		if !lim.allow(connAddrOf(r), time.Now()) {
			httpx.WriteProblem(rw, r, http.StatusTooManyRequests, apperr.RateLimited, "")
			return
		}
		org := r.PathValue("organiserId")
		body, err := io.ReadAll(io.LimitReader(r.Body, webhooks.MaxPayload+1))
		if err != nil || len(body) > webhooks.MaxPayload {
			httpx.WriteProblem(rw, r, http.StatusRequestEntityTooLarge, "invalid_request", "")
			return
		}
		ok, err := w.Sink(r.Context(), org, "/v1/public/webhook-sink/"+org, r.Header, body)
		if err != nil {
			httpx.WriteProblem(rw, r, http.StatusServiceUnavailable, apperr.Unavailable, "")
			return
		}
		if !ok {
			httpx.WriteProblem(rw, r, http.StatusUnauthorized, "unauthenticated", "The signature does not verify.")
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"verified":true}`))
	}
}

// sinkLimiter allows 60 requests a minute per address to the demo receiver (step 10 review).
type sinkLimiter struct {
	mu  sync.Mutex
	per map[string]*sinkWindow
}

type sinkWindow struct {
	start time.Time
	n     int
}

func (l *sinkLimiter) allow(addr string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.per) > 10000 {
		l.per = map[string]*sinkWindow{}
	}
	w := l.per[addr]
	if w == nil || now.Sub(w.start) > time.Minute {
		w = &sinkWindow{start: now}
		l.per[addr] = w
	}
	w.n++
	return w.n <= 60
}

func connAddrOf(r *http.Request) string {
	if a, _ := r.Context().Value(connAddrKey{}).(string); a != "" {
		return a
	}
	return r.RemoteAddr
}
