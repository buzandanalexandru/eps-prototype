package coreapi

import (
	"context"
	"net/http"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/api"
	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/lottery"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/upgrade"
	"github.com/buzandanalexandru/eps-prototype/services/internal/waitlist"
)

// Resale holds the step 9 services: face-value resale and transfers, the waitlist, lotteries and
// upgrades. Nil in contract tests without a database: every operation then answers 503.
type Resale struct {
	Resale   *resale.Service
	Waitlist *waitlist.Service
	Lottery  *lottery.Service
	Upgrade  *upgrade.Service
}

func (r raw) VisitListMyTicketResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitDelistMyTicketResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r raw) VisitTransferMyTicketResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r raw) VisitCancelMyTransferResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r raw) VisitUpgradeMyTicketResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitGetTicketTransferResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r raw) VisitAcceptTicketTransferResponse(w http.ResponseWriter) error { return r.write(w) }
func (r raw) VisitGetResaleListingsResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r raw) VisitHoldResaleListingResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r raw) VisitGetMyWaitlistResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitJoinWaitlistResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r raw) VisitLeaveWaitlistResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitGetLotteryResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r raw) VisitRegisterLotteryResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitBuyLotteryResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r raw) VisitGetLotteryOrderResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitGetResaleStatsResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r raw) VisitListLotteriesResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitCreateLotteryResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r raw) VisitDrawLotteryResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r raw) VisitDrawNextLotteryResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r raw) VisitEndLotteryResponse(w http.ResponseWriter) error           { return r.write(w) }

func (s *Server) resaleReady(ctx context.Context) (raw, bool) {
	if s.Resale == nil || s.Resale.Resale == nil || s.Tickets == nil || s.Tickets.Svc == nil {
		return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "Resale is not configured.", true)), false
	}
	return raw{}, true
}

func needBody(ctx context.Context) raw {
	return problemRaw(ctx, apperr.New(http.StatusBadRequest, "invalid_request", "A body is required.", false))
}

// ticketAnswer is the ticket in its event after a change (the live ticket page refreshes from it).
func (s *Server) ticketAnswer(ctx context.Context, ticketID string) raw {
	h, _ := holderOf(ctx)
	e, err := s.Tickets.Svc.TicketFor(ctx, h, ticketID)
	if err != nil {
		return s.fail(ctx, err)
	}
	return okRaw(e)
}

func orderRef(o *checkout.Order) map[string]string {
	return map[string]string{"orderId": o.ID, "eventId": o.EventID, "organiserId": o.OrganiserID}
}

func (s *Server) ListMyTicket(ctx context.Context, req api.ListMyTicketRequestObject) (api.ListMyTicketResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	h, ok := holderOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if _, err := s.Resale.Resale.List(ctx, h, req.TicketId.String(), req.Body.PriceMinor); err != nil {
		return s.fail(ctx, err), nil
	}
	return s.ticketAnswer(ctx, req.TicketId.String()), nil
}

func (s *Server) DelistMyTicket(ctx context.Context, req api.DelistMyTicketRequestObject) (api.DelistMyTicketResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	h, ok := holderOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if err := s.Resale.Resale.Delist(ctx, h, req.TicketId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return s.ticketAnswer(ctx, req.TicketId.String()), nil
}

func (s *Server) TransferMyTicket(ctx context.Context, req api.TransferMyTicketRequestObject) (api.TransferMyTicketResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	h, ok := holderOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	email := ""
	if req.Body != nil && req.Body.Email != nil {
		email = *req.Body.Email
	}
	x, err := s.Resale.Resale.CreateTransfer(ctx, h, req.TicketId.String(), email)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(x), nil
}

func (s *Server) CancelMyTransfer(ctx context.Context, req api.CancelMyTransferRequestObject) (api.CancelMyTransferResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	h, ok := holderOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if err := s.Resale.Resale.CancelTransfer(ctx, h, req.TicketId.String()); err != nil {
		return s.fail(ctx, err), nil
	}
	return s.ticketAnswer(ctx, req.TicketId.String()), nil
}

func (s *Server) UpgradeMyTicket(ctx context.Context, req api.UpgradeMyTicketRequestObject) (api.UpgradeMyTicketResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok || s.Resale.Upgrade == nil {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many holds from this connection. Wait a minute.", true)), nil
	}
	locale := ""
	if req.Body.Locale != nil {
		locale = string(*req.Body.Locale)
	}
	o, err := s.Resale.Upgrade.Start(ctx, b, req.TicketId.String(), req.Body.ToProductId.String(), locale)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: orderRef(o)}, nil
}

func (s *Server) GetTicketTransfer(ctx context.Context, req api.GetTicketTransferRequestObject) (api.GetTicketTransferResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	caller := ""
	if b, ok := buyerOf(ctx); ok && b.Kind == "account" {
		caller = b.ID
	}
	v, err := s.Resale.Resale.ViewTransfer(ctx, string(req.TransferToken), clientKey(ctx), caller)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) AcceptTicketTransfer(ctx context.Context, req api.AcceptTicketTransferRequestObject) (api.AcceptTicketTransferResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	v, err := s.Resale.Resale.AcceptTransfer(ctx, b, string(req.TransferToken), clientKey(ctx))
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(v), nil
}

func (s *Server) GetResaleListings(ctx context.Context, req api.GetResaleListingsRequestObject) (api.GetResaleListingsResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	live, list, err := s.Resale.Resale.Public(ctx, req.EventId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	out := map[string]any{"eventId": req.EventId.String(), "version": 0, "currency": "", "listings": list}
	if live != nil {
		out["version"], out["currency"] = live.Version, live.Currency
	}
	return raw{status: http.StatusOK, body: out, cache: "public, max-age=2"}, nil
}

func (s *Server) HoldResaleListing(ctx context.Context, req api.HoldResaleListingRequestObject) (api.HoldResaleListingResponseObject, error) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many holds from this connection. Wait a minute.", true)), nil
	}
	locale := ""
	if req.Body.Locale != nil {
		locale = string(*req.Body.Locale)
	}
	o, err := s.Resale.Resale.Buy(ctx, b, resale.BuyRequest{EventID: req.Body.EventId.String(), ListingID: req.ListingId.String(), Locale: locale})
	if err != nil {
		return s.fail(ctx, err), nil
	}
	s.holdTaken(ctx, o)
	return raw{status: http.StatusCreated, body: orderRef(o)}, nil
}

func (s *Server) waitlistReady(ctx context.Context) (raw, bool) {
	if r, ok := s.resaleReady(ctx); !ok {
		return r, false
	}
	if s.Resale.Waitlist == nil {
		return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "The waitlist is not configured.", true)), false
	}
	return raw{}, true
}

func (s *Server) GetMyWaitlist(ctx context.Context, req api.GetMyWaitlistRequestObject) (api.GetMyWaitlistResponseObject, error) {
	if r, ok := s.waitlistReady(ctx); !ok {
		return r, nil
	}
	b, _ := buyerOf(ctx)
	inst := ""
	if req.Params.Instance != nil {
		inst = *req.Params.Instance
	}
	e, err := s.Resale.Waitlist.Mine(ctx, b, req.Params.EventId.String(), req.Params.ProductId.String(), inst)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"entry": e}), nil
}

func (s *Server) JoinWaitlist(ctx context.Context, req api.JoinWaitlistRequestObject) (api.JoinWaitlistResponseObject, error) {
	if r, ok := s.waitlistReady(ctx); !ok {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many requests from this connection. Wait a minute.", true)), nil
	}
	jr := waitlist.JoinRequest{EventID: req.Body.EventId.String(), ProductID: req.Body.ProductId.String()}
	if req.Body.Instance != nil {
		jr.Instance = *req.Body.Instance
	}
	if req.Body.Outcome != nil {
		jr.Outcome = string(*req.Body.Outcome)
	}
	e, err := s.Resale.Waitlist.Join(ctx, b, jr)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"entry": e}), nil
}

func (s *Server) LeaveWaitlist(ctx context.Context, req api.LeaveWaitlistRequestObject) (api.LeaveWaitlistResponseObject, error) {
	if r, ok := s.waitlistReady(ctx); !ok {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	e, err := s.Resale.Waitlist.Leave(ctx, b, req.Body.EventId.String(), req.EntryId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"entry": e}), nil
}

func (s *Server) lotteryReady(ctx context.Context) (raw, bool) {
	if s.Resale == nil || s.Resale.Lottery == nil {
		return problemRaw(ctx, apperr.New(http.StatusServiceUnavailable, apperr.Unavailable, "Lotteries are not configured.", true)), false
	}
	return raw{}, true
}

func (s *Server) GetLottery(ctx context.Context, req api.GetLotteryRequestObject) (api.GetLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	b, _ := buyerOf(ctx)
	l, err := s.Resale.Lottery.Get(ctx, req.LotteryId.String(), b)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(l), nil
}

func (s *Server) RegisterLottery(ctx context.Context, req api.RegisterLotteryRequestObject) (api.RegisterLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	l, err := s.Resale.Lottery.Register(ctx, b, req.LotteryId.String(), req.Body.Qty, clientKey(ctx))
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(l), nil
}

func (s *Server) BuyLottery(ctx context.Context, req api.BuyLotteryRequestObject) (api.BuyLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok || s.Shop == nil {
		if ok {
			r = unavailable(ctx)
		}
		return r, nil
	}
	b, ok := buyerOf(ctx)
	if !ok {
		return needBuyer(ctx), nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	if !s.holdAllowed(ctx) {
		rateLimited.Inc()
		return problemRaw(ctx, apperr.New(http.StatusTooManyRequests, apperr.RateLimited, "Too many holds from this connection. Wait a minute.", true)), nil
	}
	l, err := s.Resale.Lottery.Get(ctx, req.LotteryId.String(), b)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	locale := "ro"
	if req.Body.Locale != nil {
		locale = string(*req.Body.Locale)
	}
	item := checkout.Item{ProductID: l.ProductID, Qty: req.Body.Qty}
	if l.Instance != nil {
		item.Instance = *l.Instance
	}
	key := ""
	if req.Params.IdempotencyKey != nil {
		key = *req.Params.IdempotencyKey
	}
	cr := checkout.CreateRequest{EventID: l.EventID, Version: l.EventVersion, Items: []checkout.Item{item}, Locale: locale, AccessCode: req.Body.Code}
	o, _, err := s.Shop.Checkout.CreateOrder(ctx, b, cr, key)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	s.holdTaken(ctx, o)
	return raw{status: http.StatusCreated, body: orderRef(o)}, nil
}

func (s *Server) GetLotteryOrder(ctx context.Context, req api.GetLotteryOrderRequestObject) (api.GetLotteryOrderResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	l, err := s.Resale.Lottery.Get(ctx, req.LotteryId.String(), checkout.Buyer{})
	if err != nil {
		return s.fail(ctx, err), nil
	}
	page := 1
	if req.Params.Page != nil {
		page = *req.Params.Page
	}
	pg, err := s.Resale.Lottery.Published(ctx, req.LotteryId.String(), page)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	seed, hash := "", ""
	if l.Seed != nil {
		seed = *l.Seed
	}
	if l.RegistrationsHash != nil {
		hash = *l.RegistrationsHash
	}
	// Review 11: one page per request, cached for good (a drawn order never changes).
	return raw{status: http.StatusOK, cache: "public, max-age=31536000, immutable", body: map[string]any{"lotteryId": l.ID, "seed": seed, "commitment": l.Commitment,
		"registrationsHash": hash, "entries": pg.Entries, "page": pg.Page, "pages": pg.Pages, "total": pg.Total,
		"ranking": "entry = hex(SHA-256(lottery id | account id)); rank = hex(HMAC-SHA256(key = seed bytes, message = entry)); registrations not flagged first, then by rank ascending; check sha256(seed) = commitment and the sealed list hash"}}, nil
}

func (s *Server) ListLotteries(ctx context.Context, req api.ListLotteriesRequestObject) (api.ListLotteriesResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	list, err := s.Resale.Lottery.List(ctx, org, req.EventId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"lotteries": list}), nil
}

func (s *Server) CreateLottery(ctx context.Context, req api.CreateLotteryRequestObject) (api.CreateLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	if req.Body == nil {
		return needBody(ctx), nil
	}
	body := req.Body
	cr := lottery.CreateRequest{ProductID: body.ProductId.String(), Name: body.Name, OpensAt: body.OpensAt.UTC(), ClosesAt: body.ClosesAt.UTC(), Tickets: body.Tickets, MaxPerPerson: body.MaxPerPerson}
	if body.Instance != nil {
		cr.Instance = *body.Instance
	}
	if body.PurchaseHours != nil {
		cr.PurchaseHours = *body.PurchaseHours
	}
	if cr.OpensAt.Before(time.Now().Add(-24 * time.Hour)) {
		return problemRaw(ctx, apperr.New(http.StatusUnprocessableEntity, "invalid_request", "Registration cannot open in the past.", false)), nil
	}
	l, err := s.Resale.Lottery.Create(ctx, org, req.EventId.String(), by(ctx), cr)
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return raw{status: http.StatusCreated, body: l}, nil
}

func (s *Server) DrawLottery(ctx context.Context, req api.DrawLotteryRequestObject) (api.DrawLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	l, err := s.Resale.Lottery.Draw(ctx, org, req.LotteryId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(l), nil
}

func (s *Server) DrawNextLottery(ctx context.Context, req api.DrawNextLotteryRequestObject) (api.DrawNextLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	l, n, err := s.Resale.Lottery.DrawNext(ctx, org, req.LotteryId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(map[string]any{"lottery": l, "added": n}), nil
}

func (s *Server) EndLottery(ctx context.Context, req api.EndLotteryRequestObject) (api.EndLotteryResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin")
	if !ok {
		return r, nil
	}
	l, err := s.Resale.Lottery.End(ctx, org, req.LotteryId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(l), nil
}

func (s *Server) GetResaleStats(ctx context.Context, req api.GetResaleStatsRequestObject) (api.GetResaleStatsResponseObject, error) {
	if r, ok := s.lotteryReady(ctx); !ok {
		return r, nil
	}
	org, r, ok := organiserRole(ctx, "owner", "admin", "finance")
	if !ok {
		return r, nil
	}
	st, err := s.Resale.Resale.StatsFor(ctx, org, req.EventId.String())
	if err != nil {
		return s.fail(ctx, err), nil
	}
	return okRaw(st), nil
}
