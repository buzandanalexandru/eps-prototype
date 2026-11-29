package waitlist

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/payments"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
)

// MaxTriesPerListing bounds how many waiting fans one listing is offered to in one pass (the next
// pass continues).
const MaxTriesPerListing = 5

// Tick allocates the listings the waitlist has first call on (at most 20 per call; the worker
// runs it every 2 seconds on the lease holder) and ends places whose window ran out or whose
// allocation was interrupted. It returns how many tickets it gave.
func (s *Service) Tick(ctx context.Context) (int, error) {
	type ref struct{ org, id string }
	var due, stale []ref
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select organiser_id::text, listing_id::text from sales.waitlist_due(20)")
		if err != nil {
			return err
		}
		for rows.Next() {
			var r ref
			if err := rows.Scan(&r.org, &r.id); err != nil {
				rows.Close()
				return err
			}
			due = append(due, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, "select organiser_id::text, entry_id::text from sales.waitlist_stale(50)")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r ref
			if err := rows.Scan(&r.org, &r.id); err != nil {
				return err
			}
			stale = append(stale, r)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	n := 0
	var first error
	for _, r := range stale {
		if err := s.resolveStale(ctx, r.org, r.id); err != nil && first == nil {
			first = err
		}
	}
	for _, r := range due {
		ok, err := s.Allocate(ctx, r.org, r.id)
		if err != nil {
			s.log().Warn("waitlist allocation failed", "organiser", r.org, "listing", r.id, "error", err.Error())
			if first == nil {
				first = err
			}
			continue
		}
		if ok {
			n++
		}
	}
	return n, first
}

type head struct {
	id, fan, provider, auth string
	identity                *string
	authorised              int64
}

// Allocate offers one listing to the waitlist, first fan first: the listing is held for them as a
// resale order (nobody else can buy it meanwhile, and the shop does not show it), their
// pre-authorisation is captured for the listing price and the order completes like any paid resale
// order (the ticket reissued to them, the seller paid out). A failed capture removes that fan with
// a notice and the next one is tried; when nobody can take it, the listing goes on the shop.
func (s *Service) Allocate(ctx context.Context, org, listingID string) (bool, error) {
	skip := []string{}
	for try := 0; try < MaxTriesPerListing; try++ {
		var h *head
		var event, ticket string
		var price int64
		var instance *string
		var product, currency, seller string
		done := false
		err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			var state string
			var pending bool
			var order *string
			err := tx.QueryRow(ctx, `select state, waitlist_pending, event_id::text, ticket_id::text, product_id::text, instance_id, price_minor, currency, seller_id, order_id::text
				from sales.resale_listings where id = $1 for update`, listingID).Scan(&state, &pending, &event, &ticket, &product, &instance, &price, &currency, &seller, &order)
			if err != nil {
				return err
			}
			if state != "listed" || !pending {
				done = true
				return nil
			}
			if order != nil {
				var st string
				if err := tx.QueryRow(ctx, "select state from sales.orders where id = $1", *order).Scan(&st); err == nil && (st == checkout.Held || st == checkout.Paying || st == checkout.PaymentFailed) {
					done = true // an allocation in progress
					return nil
				}
			}
			var e head
			err = tx.QueryRow(ctx, `select id::text, fan_id, provider, auth_id, cap_identity, authorised_minor from sales.waitlist_entries
				where event_id = $1 and product_id = $2 and coalesce(instance_id, '') = coalesce($3, '') and state = 'waiting'
				and window_ends_at > now() + interval '1 minute' and authorised_minor >= $4 and currency = $5 and fan_id <> $6 and not (id::text = any($7))
				order by flagged, created_at, id limit 1 for update skip locked`, event, product, instance, price, currency, seller, skip).
				Scan(&e.id, &e.fan, &e.provider, &e.auth, &e.identity, &e.authorised)
			if errors.Is(err, pgx.ErrNoRows) {
				// Nobody waiting can take it: it goes on the shop.
				done = true
				releasedC.Inc()
				_, err := tx.Exec(ctx, "update sales.resale_listings set waitlist_pending = false, updated_at = now() where id = $1", listingID)
				return err
			}
			if err != nil {
				return err
			}
			h = &e
			_, err = tx.Exec(ctx, "update sales.waitlist_entries set state = 'allocating', listing_id = $2, allocating_at = now(), updated_at = now() where id = $1", e.id, listingID)
			return err
		})
		if err != nil || done {
			return false, err
		}
		ok, retry, err := s.give(ctx, org, event, listingID, price, h)
		if err != nil || ok || !retry {
			return ok, err
		}
		skip = append(skip, h.id)
	}
	return false, nil
}

// give creates the resale order for a waiting fan, captures and completes it. retry: try the next
// fan (this one was removed).
func (s *Service) give(ctx context.Context, org, event, listingID string, price int64, h *head) (ok, retry bool, err error) {
	identity := ""
	if h.identity != nil {
		identity = *h.identity
	}
	o, err := s.Resale.Buy(ctx, checkout.Buyer{ID: h.fan, Kind: "account"}, resale.BuyRequest{EventID: event, ListingID: listingID, Waitlist: h.id, CapIdentity: identity, HoldFor: AllocationHold})
	if err != nil {
		// The fan cannot take it now: another live order for the event keeps their place (they are
		// passed over this time); at their cap or for any other reason the place ends.
		var p *apperr.Problem
		if errors.As(err, &p) && p.Code == resale.CodeLiveOrder {
			if err := s.backInLine(ctx, org, h.id); err != nil {
				return false, false, err
			}
			return false, true, nil
		}
		reason := "unavailable"
		if errors.As(err, &p) {
			reason = p.Code
		}
		s.endEntry(ctx, org, h, "failed", "cannot_buy:"+trim(reason, 28), true)
		return false, true, nil
	}
	if err := s.setOrder(ctx, org, h.id, o.ID); err != nil {
		return false, false, err
	}
	pr := s.Providers[h.provider]
	if pr == nil {
		s.cancelOrder(ctx, o)
		s.endEntry(ctx, org, h, "failed", "provider", true)
		return false, true, nil
	}
	a, err := pr.Capture(ctx, h.auth, price, "wlc-"+h.id+"-"+listingID[:8])
	switch {
	case err == nil && a.Status == "captured":
		return s.complete(ctx, org, o, h)
	case err != nil && (errors.Is(err, payments.ErrTimeout)):
		// Unknown: the stale pass asks the provider by the authorisation later.
		return false, false, nil
	default:
		captureFailC.Inc()
		s.cancelOrder(ctx, o)
		s.endEntry(ctx, org, h, "failed", "capture_failed", true)
		s.log().Info("waitlist capture failed", "organiser", org, "entry", h.id)
		return false, true, nil
	}
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Service) setOrder(ctx context.Context, org, entry, order string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set order_id = $2, updated_at = now() where id = $1", entry, order)
		return err
	})
}

// complete pays the fan's resale order with the capture (checkout.Complete, the one success path):
// a ticket that can no longer change hands refunds the capture and ends the place.
func (s *Service) complete(ctx context.Context, org string, o *checkout.Order, h *head) (bool, bool, error) {
	out, err := s.Checkout.Complete(ctx, org, o.ID, "wl:"+h.id, "waitlist pre-authorisation captured", nil)
	if err != nil {
		return false, false, err
	}
	if out.Refund {
		if pr := s.Providers[h.provider]; pr != nil {
			if _, err := pr.RefundCapture(context.WithoutCancel(ctx), h.auth); err != nil {
				s.log().Warn("waitlist refund failed", "entry", h.id, "error", err.Error())
			}
		}
		s.endEntry(ctx, org, h, "ended", "ticket_gone", false)
		return false, false, nil
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set state = 'allocated', captured_minor = $2, ended_at = now(), updated_at = now() where id = $1", h.id, o.TotalMinor)
		return err
	})
	if err != nil {
		return false, false, err
	}
	allocatedC.Inc()
	s.log().Info("waitlist allocated", "organiser", org, "entry", h.id, "order", o.ID)
	return true, false, nil
}

func (s *Service) cancelOrder(ctx context.Context, o *checkout.Order) {
	if _, err := s.Checkout.Cancel(context.WithoutCancel(ctx), o); err != nil {
		s.log().Warn("waitlist order cancel failed", "order", o.ID, "error", err.Error())
	}
}

// endEntry ends a place (failed, expired, ended) with its reason, voiding the authorisation.
func (s *Service) endEntry(ctx context.Context, org string, h *head, state, reason string, void bool) {
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set state = $2, reason = $3, ended_at = now(), updated_at = now() where id = $1 and state in ('waiting', 'allocating')", h.id, state, reason)
		return err
	})
	if err != nil {
		s.log().Warn("waitlist entry end failed", "entry", h.id, "error", err.Error())
	}
	if void {
		if pr := s.Providers[h.provider]; pr != nil {
			_, _ = pr.Void(context.WithoutCancel(ctx), h.auth)
		}
	}
}

// resolveStale ends a place whose window ran out (voided) and resolves an allocation interrupted
// between capture and completion by asking the provider: captured means the order completes (its
// late-payment path, or a refund when the ticket went elsewhere); not captured puts the fan back
// in line (it was not their fault) after the order is cancelled.
func (s *Service) resolveStale(ctx context.Context, org, id string) error {
	var h head
	var state string
	var order *string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select id::text, fan_id, provider, auth_id, cap_identity, authorised_minor, state, order_id::text from sales.waitlist_entries where id = $1", id).
			Scan(&h.id, &h.fan, &h.provider, &h.auth, &h.identity, &h.authorised, &state, &order)
	})
	if err != nil {
		return err
	}
	if state == "waiting" {
		expiredC.Inc()
		s.endEntry(ctx, org, &h, "expired", "window_ended", true)
		return nil
	}
	pr := s.Providers[h.provider]
	if pr == nil || order == nil {
		return s.backInLine(ctx, org, h.id)
	}
	a, err := pr.GetAuthorisation(ctx, h.auth)
	if err != nil {
		return err
	}
	o, err := s.Checkout.GetIn(ctx, org, *order)
	if err != nil {
		return err
	}
	if a.Status == "captured" {
		_, _, err := s.complete(ctx, org, o, &h)
		return err
	}
	if o.State == checkout.Held || o.State == checkout.PaymentFailed {
		s.cancelOrder(ctx, o)
	}
	if a.Status != "authorised" {
		s.endEntry(ctx, org, &h, "failed", "authorisation_"+trim(a.Status, 20), true)
		return nil
	}
	return s.backInLine(ctx, org, h.id)
}

func (s *Service) backInLine(ctx context.Context, org, id string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set state = 'waiting', listing_id = null, order_id = null, allocating_at = null, updated_at = now() where id = $1 and state = 'allocating'", id)
		return err
	})
}

// Run allocates every 2 seconds until ctx ends (the worker's lease holder).
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				s.log().Warn("waitlist tick", "error", err.Error())
			}
		}
	}
}
