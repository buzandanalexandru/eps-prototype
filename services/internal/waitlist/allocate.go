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

// PassOver is how long a fan passed over for a listing (another live order of theirs for the
// event) is not offered another one (review 19: carried across passes, so the next fans are
// reached instead of the same head again).
const PassOver = time.Minute

// Allocate offers one listing to the waitlist, first fan first: the listing is held for them as a
// resale order (nobody else can buy it meanwhile, and the shop does not show it), their
// pre-authorisation is captured for the listing price and the order completes like any paid resale
// order (the ticket reissued to them, the seller paid out). A failed capture removes that fan with
// a notice and the next one is tried; when nobody can take it, the listing goes on the shop.
//
// The claim is atomic (review 2): under the listing's row lock the allocator marks the head entry
// allocating on this listing, and while any entry is allocating on it no other allocator touches
// it (neither gives it to the next fan nor releases it to the shop). Errors that are not the fan's
// own (resale off or closed, the listing gone, the database, Redis, a provider outage) put the fan
// back in line and stop on this listing; only the fan's own refusal (their cap) or a definite
// decline at capture ends a place.
func (s *Service) Allocate(ctx context.Context, org, listingID string) (bool, error) {
	for try := 0; try < MaxTriesPerListing; try++ {
		var h *head
		var event string
		var price int64
		done := false
		err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			var state, ticket, product, currency, seller string
			var instance, order *string
			var pending bool
			err := tx.QueryRow(ctx, `select state, waitlist_pending, event_id::text, ticket_id::text, product_id::text, instance_id, price_minor, currency, seller_id, order_id::text
				from sales.resale_listings where id = $1 for update`, listingID).Scan(&state, &pending, &event, &ticket, &product, &instance, &price, &currency, &seller, &order)
			if err != nil {
				return err
			}
			if state != "listed" || !pending {
				done = true
				return nil
			}
			// Resale closed or switched off: nothing is given (the close sweep withdraws it).
			if live, rule, err := s.Resale.Policy(ctx, event); err != nil {
				return err
			} else if resale.OpenProblem(live, rule, s.now()) != nil {
				done = true
				return nil
			}
			// An allocation in progress: another allocator claimed it.
			var claimed bool
			if err := tx.QueryRow(ctx, "select exists (select 1 from sales.waitlist_entries where listing_id = $1 and state = 'allocating')", listingID).Scan(&claimed); err != nil {
				return err
			}
			if claimed {
				done = true
				return nil
			}
			if order != nil {
				var st string
				if err := tx.QueryRow(ctx, "select state from sales.orders where id = $1", *order).Scan(&st); err == nil && (st == checkout.Held || st == checkout.Paying || st == checkout.PaymentFailed) {
					done = true
					return nil
				}
			}
			var e head
			err = tx.QueryRow(ctx, `select id::text, fan_id, provider, auth_id, cap_identity, authorised_minor from sales.waitlist_entries
				where event_id = $1 and product_id = $2 and coalesce(instance_id, '') = coalesce($3, '') and state = 'waiting'
				and window_ends_at > now() + interval '1 minute' and authorised_minor >= $4 and currency = $5 and fan_id <> $6
				and (skip_until is null or skip_until <= now())
				order by flagged, created_at, id limit 1 for update skip locked`, event, product, instance, price, currency, seller).
				Scan(&e.id, &e.fan, &e.provider, &e.auth, &e.identity, &e.authorised)
			if errors.Is(err, pgx.ErrNoRows) {
				done = true
				// Fans passed over for now still wait: the listing stays theirs a while (the next
				// pass tries again); only when nobody waiting could take it does it go on the shop.
				var later bool
				if err := tx.QueryRow(ctx, `select exists (select 1 from sales.waitlist_entries where event_id = $1 and product_id = $2
					and coalesce(instance_id, '') = coalesce($3, '') and state = 'waiting' and window_ends_at > now() + interval '1 minute'
					and authorised_minor >= $4 and currency = $5 and fan_id <> $6 and skip_until > now())`, event, product, instance, price, currency, seller).Scan(&later); err != nil {
					return err
				}
				if later {
					_, err := tx.Exec(ctx, "update sales.resale_listings set updated_at = now() where id = $1", listingID)
					return err
				}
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
		ok, next, err := s.give(ctx, org, event, listingID, price, h)
		if err != nil || ok || !next {
			return ok, err
		}
	}
	// Review 19: the listing goes to the back of the due list, so others are reached.
	_ = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.resale_listings set updated_at = now() where id = $1", listingID)
		return err
	})
	return false, nil
}

// give creates the resale order for a waiting fan, captures and completes it. next: try the next
// fan now (this one was removed or passed over); otherwise stop on this listing for this pass.
func (s *Service) give(ctx context.Context, org, event, listingID string, price int64, h *head) (ok, next bool, err error) {
	identity := ""
	if h.identity != nil {
		identity = *h.identity
	}
	o, err := s.Resale.Buy(ctx, checkout.Buyer{ID: h.fan, Kind: "account"}, resale.BuyRequest{EventID: event, ListingID: listingID, Waitlist: h.id, CapIdentity: identity, HoldFor: AllocationHold})
	if err != nil {
		var p *apperr.Problem
		code := ""
		if errors.As(err, &p) {
			code = p.Code
		}
		switch code {
		case resale.CodeLiveOrder:
			// Another live order of theirs for the event: passed over for now, place kept.
			if err := s.backInLine(ctx, org, h.id, PassOver); err != nil {
				return false, false, err
			}
			return false, true, nil
		case apperr.CapReached:
			// The fan's own refusal: at their cap per person, the place ends.
			s.endEntry(ctx, org, h, "failed", "cannot_buy:cap", true)
			return false, true, nil
		}
		// Not the fan's doing (resale off or closed, the listing gone, the database, Redis):
		// back in line, and stop on this listing.
		s.log().Info("waitlist allocation deferred", "organiser", org, "entry", h.id, "listing", listingID, "code", code)
		if berr := s.backInLine(ctx, org, h.id, 0); berr != nil {
			return false, false, berr
		}
		if p == nil {
			return false, false, err
		}
		return false, false, nil
	}
	pr := s.Providers[h.provider]
	if pr == nil {
		s.cancelOrder(ctx, o)
		if err := s.backInLine(ctx, org, h.id, 0); err != nil {
			return false, false, err
		}
		return false, false, errors.New("waitlist: provider " + h.provider + " is not configured")
	}
	// Just before capture: the order still holds the listing and resale is open (a capture is
	// never taken for a ticket that cannot be given).
	if okNow, err := s.stillGivable(ctx, org, o, listingID); err != nil || !okNow {
		s.cancelOrder(ctx, o)
		if berr := s.backInLine(ctx, org, h.id, 0); berr != nil {
			return false, false, berr
		}
		return false, false, err
	}
	a, err := pr.Capture(ctx, h.auth, price, "wlc-"+h.id+"-"+listingID[:8])
	switch {
	case err == nil && a.Status == "captured":
		return s.complete(ctx, org, o, h)
	case errors.Is(err, payments.ErrTimeout):
		// Unknown: the stale pass asks the provider by the authorisation later.
		return false, false, nil
	case errors.Is(err, payments.ErrUnavailable):
		// The provider did not take the call (an outage): nothing was captured; the fan keeps
		// their place and the listing is tried again on the next pass.
		s.cancelOrder(ctx, o)
		if err := s.backInLine(ctx, org, h.id, 0); err != nil {
			return false, false, err
		}
		s.log().Info("waitlist capture deferred: provider unavailable", "organiser", org, "entry", h.id)
		return false, false, nil
	default:
		// A definite answer: declined at capture, or the authorisation cannot be captured.
		captureFailC.Inc()
		s.cancelOrder(ctx, o)
		s.endEntry(ctx, org, h, "failed", "capture_failed", true)
		s.log().Info("waitlist capture failed", "organiser", org, "entry", h.id)
		return false, true, nil
	}
}

func (s *Service) stillGivable(ctx context.Context, org string, o *checkout.Order, listingID string) (bool, error) {
	live, rule, err := s.Resale.Policy(ctx, o.EventID)
	if err != nil {
		return false, err
	}
	if resale.OpenProblem(live, rule, s.now()) != nil {
		return false, nil
	}
	var ok bool
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select exists (select 1 from sales.resale_listings l join sales.orders o on o.id = l.order_id
			where l.id = $1 and l.state = 'listed' and l.order_id = $2 and o.state = 'held')`, listingID, o.ID).Scan(&ok)
	})
	return ok, err
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// complete pays the fan's resale order with the capture (checkout.Complete, the one success path).
// A ticket that could no longer change hands after the capture refunds it; the authorisation is
// spent then, so the place ends with that reason (the fan may join again: recorded in design).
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
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set state = 'allocated', captured_minor = $2, voided_at = now(), ended_at = now(), updated_at = now() where id = $1 and state = 'allocating'", h.id, o.TotalMinor)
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

// endEntry ends a place (failed, expired, ended) with its reason, voiding the authorisation (a
// void that does not go through is retried by the stale pass: voided_at stays empty).
func (s *Service) endEntry(ctx context.Context, org string, h *head, state, reason string, void bool) {
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `update sales.waitlist_entries set state = $2, reason = $3, ended_at = now(), updated_at = now(),
			voided_at = case when $4 then null else now() end where id = $1 and state in ('waiting', 'allocating')`, h.id, state, reason, void)
		return err
	})
	if err != nil {
		s.log().Warn("waitlist entry end failed", "entry", h.id, "error", err.Error())
		return
	}
	if void {
		s.void(ctx, org, h.id, h.provider, h.auth)
	}
}

// void voids an ended place's authorisation and records it once the provider gave a definite
// answer (voided, or already captured, expired or unknown to it).
func (s *Service) void(ctx context.Context, org, id, provider, auth string) {
	pr := s.Providers[provider]
	if pr == nil {
		return
	}
	_, err := pr.Void(context.WithoutCancel(ctx), auth)
	if err != nil && (errors.Is(err, payments.ErrUnavailable) || errors.Is(err, payments.ErrTimeout)) {
		s.log().Warn("waitlist void failed; retried later", "entry", id, "error", err.Error())
		return
	}
	_ = db.WithTx(context.WithoutCancel(ctx), s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "update sales.waitlist_entries set voided_at = now() where id = $1 and voided_at is null and state not in ('waiting', 'allocating')", id)
		return err
	})
}

// resolveStale ends a place whose window ran out (voided), voids an ended place whose void did not
// go through, and resolves an allocation interrupted between capture and completion by asking the
// provider: captured means the order completes (its late-payment path, or a refund when the ticket
// went elsewhere); not captured puts the fan back in line (it was not their fault) after the order
// is cancelled.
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
	switch state {
	case "waiting":
		expiredC.Inc()
		s.endEntry(ctx, org, &h, "expired", "window_ended", true)
		return nil
	case "allocating":
	default:
		s.void(ctx, org, h.id, h.provider, h.auth)
		return nil
	}
	pr := s.Providers[h.provider]
	if pr == nil || order == nil {
		return s.backInLine(ctx, org, h.id, 0)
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
	return s.backInLine(ctx, org, h.id, 0)
}

// backInLine puts an allocating fan back in their place (same join time); skip > 0 passes them
// over for that long.
func (s *Service) backInLine(ctx context.Context, org, id string, skip time.Duration) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `update sales.waitlist_entries set state = 'waiting', listing_id = null, order_id = null, allocating_at = null,
			skip_until = case when $2::bigint > 0 then now() + make_interval(secs => $2::bigint) else null end, updated_at = now()
			where id = $1 and state = 'allocating'`, id, int64(skip/time.Second))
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
