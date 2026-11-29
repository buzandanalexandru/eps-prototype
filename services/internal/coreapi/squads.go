package coreapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/buzandanalexandru/eps-prototype/services/internal/api"
	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/squad"
)

// Squad buy (step 8): the /v1/shop/squads and /v1/shop/squad-links operations. The browser reaches
// them through /api/shop/... like the rest of the shop, with the visitor's account or guest token.

func (r raw) VisitCreateSquadResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitGetSquadResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitReplaceSquadLinkResponse(w http.ResponseWriter) error { return r.write(w) }
func (r raw) VisitReleaseSquadSeatResponse(w http.ResponseWriter) error { return r.write(w) }
func (r raw) VisitCoverSquadSeatResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r raw) VisitGetSquadLinkResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r raw) VisitJoinSquadResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitClaimSquadSeatResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r raw) VisitGiveSquadSeatResponse(w http.ResponseWriter) error    { return r.write(w) }

// notModified answers a poll whose version is current (review D-f).
func notModified() raw { return raw{status: http.StatusNotModified} }

func since(v *api.SquadVersion) string {
	if v == nil {
		return ""
	}
	return *v
}

// handoverAllowed applies the per-client hold limits to joins, covers and leaves (review D-d).
func (s *Server) handoverAllowed(ctx context.Context) raw {
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many holds from this connection. Wait a minute.", true))
	}
	return raw{}
}

func (s *Server) squadsReady() bool { return s.Shop != nil && s.Squads != nil }

func squadsUnavailable(ctx context.Context) raw {
	return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "Squad buy is not configured.", true))
}

func (s *Server) CreateSquad(ctx context.Context, req api.CreateSquadRequestObject) (api.CreateSquadResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return problemRaw(ctx, apperr.New(http.StatusBadRequest, "invalid_request", "A body is required.", false)), nil
	}
	// A squad is one hold for the per-client limits (review D-h of step 4).
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many holds from this connection. Wait a minute.", true)), nil
	}
	key := ""
	if req.Params.IdempotencyKey != nil {
		key = *req.Params.IdempotencyKey
	}
	body := req.Body
	r := squad.CreateRequest{EventID: body.EventId.String(), Version: body.Version, ProductID: body.ProductId.String(), Size: body.Size, LeaderName: body.LeaderName}
	if body.Instance != nil {
		r.Instance = *body.Instance
	}
	if body.Locale != nil {
		r.Locale = string(*body.Locale)
	}
	out, err := s.Squads.Create(ctx, withPass(b, req.Params.XEPSPass, req.Params.XEPSSession), r, key)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	if o, err := s.Shop.Checkout.GetIn(ctx, out.Squad.OrganiserOf(), out.LeaderOrderID); err == nil {
		s.holdTaken(ctx, o)
	}
	return raw{status: http.StatusCreated, body: out}, nil
}

func (s *Server) GetSquad(ctx context.Context, req api.GetSquadRequestObject) (api.GetSquadResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	v, err := s.Squads.ViewSince(ctx, b, req.SquadId.String(), since(req.Params.V))
	if errors.Is(err, squad.ErrNotModified) {
		return notModified(), nil
	}
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) GiveSquadSeat(ctx context.Context, req api.GiveSquadSeatRequestObject) (api.GiveSquadSeatResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	v, err := s.Squads.Give(ctx, b, req.SquadId.String(), req.SeatNo)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) ReplaceSquadLink(ctx context.Context, req api.ReplaceSquadLinkRequestObject) (api.ReplaceSquadLinkResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	v, err := s.Squads.ReplaceLink(ctx, b, req.SquadId.String(), req.SeatNo)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) ReleaseSquadSeat(ctx context.Context, req api.ReleaseSquadSeatRequestObject) (api.ReleaseSquadSeatResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	v, err := s.Squads.Release(ctx, b, req.SquadId.String(), req.SeatNo)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) CoverSquadSeat(ctx context.Context, req api.CoverSquadSeatRequestObject) (api.CoverSquadSeatResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if r := s.handoverAllowed(ctx); r.status != 0 {
		return r, nil
	}
	out, err := s.Squads.Cover(ctx, b, req.SquadId.String(), req.SeatNo)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(out), nil
}

func (s *Server) GetSquadLink(ctx context.Context, req api.GetSquadLinkRequestObject) (api.GetSquadLinkResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	v, err := s.Squads.LinkViewSince(ctx, b, req.SquadToken, clientKey(ctx), since(req.Params.V))
	if errors.Is(err, squad.ErrNotModified) {
		return notModified(), nil
	}
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) JoinSquad(ctx context.Context, req api.JoinSquadRequestObject) (api.JoinSquadResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return problemRaw(ctx, apperr.New(http.StatusBadRequest, "invalid_request", "A body is required.", false)), nil
	}
	if r := s.handoverAllowed(ctx); r.status != 0 {
		return r, nil
	}
	name := ""
	if req.Body.DisplayName != nil {
		name = *req.Body.DisplayName
	}
	out, err := s.Squads.Join(ctx, b, req.SquadToken, clientKey(ctx), name)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	if o, err := s.Shop.Checkout.GetIn(ctx, out.Squad.OrganiserOf(), out.OrderID); err == nil {
		s.holdTaken(ctx, o)
	}
	return okRaw(out), nil
}

func (s *Server) ClaimSquadSeat(ctx context.Context, req api.ClaimSquadSeatRequestObject) (api.ClaimSquadSeatResponseObject, error) {
	if !s.squadsReady() {
		return squadsUnavailable(ctx), nil
	}
	b, _ := buyerOf(ctx)
	name := ""
	if req.Body != nil && req.Body.DisplayName != nil {
		name = *req.Body.DisplayName
	}
	v, err := s.Squads.Claim(ctx, b, req.SquadToken, clientKey(ctx), name)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

// leaveSquad is a seat order's Cancel (step 8): a friend gives the seat back to the squad (its
// unit stays held); the leader's own order of a forming squad is cancelled as usual and the squad
// then expires.
func (s *Server) leaveSquad(ctx context.Context, o *checkout.Order) (*checkout.Order, bool, error) {
	if s.Squads == nil || o.SquadID == nil {
		return nil, false, nil
	}
	b, _ := buyerOf(ctx)
	handled, err := s.Squads.Leave(ctx, b, o)
	if err != nil || !handled {
		return nil, handled, err
	}
	cur, err := s.Shop.Checkout.GetIn(ctx, o.OrganiserID, o.ID)
	return cur, true, err
}

// settleSquad brings a seat order's squad up to date at once (after a payment or a cancel; the
// worker's sweep is the backstop).
func (s *Server) settleSquad(ctx context.Context, o *checkout.Order) {
	if s.Squads != nil && o != nil && o.SquadID != nil {
		s.Squads.SettleOrder(ctx, o)
	}
}
