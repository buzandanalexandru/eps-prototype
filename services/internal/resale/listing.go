package resale

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Listing is a resale listing as its seller sees it.
type Listing struct {
	ID          string    `json:"id"`
	TicketID    string    `json:"ticketId"`
	EventID     string    `json:"eventId"`
	ProductID   string    `json:"productId"`
	Instance    *string   `json:"instance,omitempty"`
	PriceMinor  int64     `json:"priceMinor"`
	FeeMinor    int64     `json:"feeMinor"`
	FaceMinor   int64     `json:"faceMinor"`
	PayoutMinor int64     `json:"payoutMinor"`
	Currency    string    `json:"currency"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"createdAt"`
}

// List offers a ticket the account holds for resale at a price between 1 and its face value
// (design D1 to D3): the server enforces the cap. The ticket is paused while listed (no codes, the
// door refuses it), so it can never be used and sold at once; delisting makes it valid again. When
// fans wait for this product (design D6), the waitlist has first call: the listing stays off the
// shop until the allocator gave it to one of them or found nobody who can take it.
func (s *Service) List(ctx context.Context, h tickets.Holder, ticketID string, price int64) (*Listing, error) {
	if h.Kind != "account" {
		return nil, signIn()
	}
	org, err := s.Tickets.OrganiserOf(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	var out *Listing
	var pending bool
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		t, err := s.lockHeld(ctx, tx, h, ticketID)
		if err != nil {
			return err
		}
		live, rule, err := s.Policy(ctx, t.EventID)
		if err != nil {
			return err
		}
		now := s.now()
		if p := OpenProblem(live, rule, now); p != nil {
			return p
		}
		if reason, err := BlockedTx(ctx, tx, t, now); err != nil {
			return err
		} else if reason != "" {
			return BlockedProblem(reason)
		}
		face, err := FaceTx(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		// Review 23: a ticket is resold in the currency it was bought in.
		var cur string
		if err := tx.QueryRow(ctx, "select currency from sales.orders where id = $1", t.OrderID).Scan(&cur); err != nil {
			return err
		}
		if cur != live.Currency {
			return BlockedProblem("currency")
		}
		fee := rule.FeeMinor
		if price < 1 || price > face || price <= fee {
			return problem(http.StatusUnprocessableEntity, CodePrice, "The price must be at most the face value and above the resale fee.").
				With("maxMinor", face).With("minMinor", fee+1).With("currency", live.Currency)
		}
		// The waitlist has first call when someone waiting could pay this price (design D6).
		if err := tx.QueryRow(ctx, `select exists (select 1 from sales.waitlist_entries w where w.event_id = $1 and w.product_id = $2
			and coalesce(w.instance_id, '') = coalesce($3, '') and w.state = 'waiting' and w.window_ends_at > now() + interval '1 minute'
			and w.authorised_minor >= $4 and w.currency = $5 and w.fan_id <> $6)`, t.EventID, t.ProductID, t.InstanceID, price, live.Currency, h.ID).Scan(&pending); err != nil {
			return err
		}
		l := &Listing{ID: uuid.NewString(), TicketID: t.ID, EventID: t.EventID, ProductID: t.ProductID, Instance: t.InstanceID, PriceMinor: price, FeeMinor: fee,
			FaceMinor: face, PayoutMinor: price - fee, Currency: live.Currency, State: "listed", CreatedAt: now}
		if _, err := tx.Exec(ctx, `insert into sales.resale_listings (id, organiser_id, event_id, ticket_id, generation, product_id, instance_id, seller_id,
			price_minor, fee_minor, face_minor, currency, state, waitlist_pending, created_at, updated_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'listed', $13, $14, $14)`,
			l.ID, org, t.EventID, t.ID, t.Generation, t.ProductID, t.InstanceID, h.ID, price, fee, face, live.Currency, pending, now); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return BlockedProblem("listed")
			}
			return err
		}
		// Paused while listed: no codes, and the door refuses it (a suspension row the door syncs).
		if _, err := tx.Exec(ctx, "update sales.tickets set state = 'suspended', updated_at = now() where id = $1", t.ID); err != nil {
			return err
		}
		g := t.Generation
		if _, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "resale.listed", OrganiserID: org, EventID: t.EventID,
			Payload: map[string]any{"listingId": l.ID, "ticketId": t.ID, "productId": t.ProductID, "priceMinor": price, "faceMinor": face, "currency": live.Currency}}); err != nil {
			return err
		}
		if _, err := tickets.FeedTx(ctx, tx, org, t.EventID, "suspended", t.ID, &g, map[string]any{"reason": "listed"}); err != nil {
			return err
		}
		out = l
		return nil
	})
	if err != nil {
		return nil, err
	}
	listedC.Inc()
	s.log().Info("resale listed", "organiser", org, "listing", out.ID, "ticket", out.TicketID, "waitlist", pending)
	if pending && s.Listed != nil {
		s.Listed(context.WithoutCancel(ctx), org, out.ID)
	}
	return out, nil
}

// heldBy is the live order holding a listing ("" when none): the order the listing names, while it
// is held, paying or its payment failed (its hold ends with the order).
func heldBy(ctx context.Context, tx pgx.Tx, listingOrder *string) (string, error) {
	if listingOrder == nil {
		return "", nil
	}
	var st string
	err := tx.QueryRow(ctx, "select state from sales.orders where id = $1", *listingOrder).Scan(&st)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, l := range checkout.LiveStates {
		if st == l {
			return *listingOrder, nil
		}
	}
	return "", nil
}

// Delist withdraws the account's listing of a ticket while no buyer holds it (a buyer paying for it
// keeps it until their hold ends); the ticket is valid for the seller again.
func (s *Service) Delist(ctx context.Context, h tickets.Holder, ticketID string) error {
	if h.Kind != "account" {
		return signIn()
	}
	org, err := s.Tickets.OrganiserOf(ctx, ticketID)
	if err != nil {
		return err
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		t, err := s.lockHeld(ctx, tx, h, ticketID)
		if err != nil {
			return err
		}
		var id string
		var order *string
		err = tx.QueryRow(ctx, "select id::text, order_id::text from sales.resale_listings where ticket_id = $1 and state = 'listed' for update", t.ID).Scan(&id, &order)
		if errors.Is(err, pgx.ErrNoRows) {
			return problem(http.StatusConflict, CodeNotListed, "This ticket is not listed.")
		}
		if err != nil {
			return err
		}
		if held, err := heldBy(ctx, tx, order); err != nil {
			return err
		} else if held != "" {
			return problem(http.StatusConflict, CodeHeld, "A buyer is paying for this ticket right now. Try again in a few minutes.")
		}
		if _, err := tx.Exec(ctx, "update sales.resale_listings set state = 'withdrawn', end_reason = 'seller', ended_at = now(), updated_at = now() where id = $1", id); err != nil {
			return err
		}
		return liftTx(ctx, tx, t, "delisted")
	})
	if err == nil {
		delistedC.Inc()
	}
	return err
}

// liftTx makes a ticket paused by its listing valid again, with a "lifted" row the door syncs.
func liftTx(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, reason string) error {
	tag, err := tx.Exec(ctx, "update sales.tickets set state = 'valid', updated_at = now() where id = $1 and state = 'suspended'", t.ID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	g := t.Generation
	_, err = tickets.FeedTx(ctx, tx, t.OrganiserID, t.EventID, "lifted", t.ID, &g, map[string]any{"reason": reason})
	return err
}

// PublicListing is a listing the shop shows (no personal data).
type PublicListing struct {
	ID         string  `json:"id"`
	ProductID  string  `json:"productId"`
	Instance   *string `json:"instance,omitempty"`
	PriceMinor int64   `json:"priceMinor"`
	FaceMinor  int64   `json:"faceMinor"`
}

// PublicPerProduct is how many listings the shop shows per product and day (review 18): the
// cheapest; a buyer who loses one race takes the next.
const PublicPerProduct = 10

// Public is an event's listings on offer now (none held by a buyer, none the waitlist has first
// call on), cheapest first, the cheapest PublicPerProduct of each product and day. None while
// resale is closed (review 5).
func (s *Service) Public(ctx context.Context, eventID string) (*snapshot.Snapshot, []PublicListing, error) {
	live, rule, err := s.Policy(ctx, eventID)
	if err != nil || OpenProblem(live, rule, s.now()) != nil {
		return live, []PublicListing{}, err
	}
	out := []PublicListing{}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, live.OrganiserID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select id, product_id, instance_id, price_minor, face_minor from (
			select l.id::text as id, l.product_id::text as product_id, l.instance_id, l.price_minor, l.face_minor, l.created_at,
				row_number() over (partition by l.product_id, l.instance_id order by l.price_minor, l.created_at) as n
			from sales.resale_listings l
			where l.event_id = $1 and l.state = 'listed' and not l.waitlist_pending
			and not exists (select 1 from sales.orders o where o.id = l.order_id and o.state in ('held', 'paying', 'payment_failed'))) x
			where n <= $2 order by price_minor, created_at`, eventID, PublicPerProduct)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p PublicListing
			if err := rows.Scan(&p.ID, &p.ProductID, &p.Instance, &p.PriceMinor, &p.FaceMinor); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return live, out, err
}

// Extras fills a holder's item with its face value, what resale allows now, its listing and a
// pending transfer (tickets.Service.Extras).
func (s *Service) Extras(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, _ *snapshot.Snapshot, it *tickets.Item) {
	if face, err := FaceTx(ctx, tx, t.ID); err == nil {
		it.FaceMinor = face
	}
	live, rule, err := s.Policy(ctx, t.EventID)
	if err != nil || live == nil || rule == nil || !rule.Enabled || live.Rehearsal || t.State == tickets.Cancelled {
		return
	}
	now := s.now()
	r := &tickets.ItemResale{FeeMinor: rule.FeeMinor, MaxMinor: it.FaceMinor}
	if open, closes := rule.Open(now); !closes.IsZero() {
		c := closes.UTC()
		r.ClosesAt = &c
		if !open {
			r.Blocked = "closed"
			if now.Before(closes) {
				r.Blocked = "not_open"
			}
		}
	}
	var l tickets.ItemListing
	var order *string
	err = tx.QueryRow(ctx, "select id::text, price_minor, fee_minor, order_id::text from sales.resale_listings where ticket_id = $1 and state = 'listed'", t.ID).Scan(&l.ID, &l.PriceMinor, &l.FeeMinor, &order)
	if err == nil {
		l.PayoutMinor = l.PriceMinor - l.FeeMinor
		if held, _ := heldBy(ctx, tx, order); held != "" {
			l.Held = true
		}
		r.Listing = &l
	}
	var x tickets.ItemTransfer
	if err := tx.QueryRow(ctx, "select id::text, expires_at, recipient_hint from sales.ticket_transfers where ticket_id = $1 and state = 'pending' and expires_at > $2", t.ID, now).Scan(&x.ID, &x.ExpiresAt, &x.Hint); err == nil {
		it.Transfer = &x
	}
	if r.Blocked == "" {
		if reason, err := BlockedTx(ctx, tx, t, now); err == nil && reason != "" {
			r.Blocked = reason
		}
	}
	r.CanList = r.Blocked == ""
	it.Resale = r
}

// Listed reports whether a paused ticket is paused by a listing (tickets.Service.Listed).
func (s *Service) IsListed(ctx context.Context, t *tickets.Ticket) bool {
	var ok bool
	_ = db.WithTx(ctx, s.Pool, db.RoleCore, t.OrganiserID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select exists (select 1 from sales.resale_listings where ticket_id = $1 and state = 'listed')", t.ID).Scan(&ok)
	})
	return ok
}

// Moved lists the holder's tickets that left them under this organiser: sold (with the payout) or
// transferred (tickets.Service.Moved).
func (s *Service) Moved(ctx context.Context, tx pgx.Tx, holder string) ([]tickets.MovedTicket, error) {
	rows, err := tx.Query(ctx, `select l.ticket_id::text, l.event_id::text, l.product_id::text, 'sold', l.ended_at, l.price_minor - l.fee_minor, l.price_minor, l.currency, t.snapshot_version
			from sales.resale_listings l join sales.tickets t on t.organiser_id = l.organiser_id and t.id = l.ticket_id
			where l.seller_id = $1 and l.state = 'sold'
		union all select x.ticket_id::text, x.event_id::text, t.product_id::text, 'transferred', x.ended_at, null, null, '', t.snapshot_version
			from sales.ticket_transfers x join sales.tickets t on t.organiser_id = x.organiser_id and t.id = x.ticket_id
			where x.sender_id = $1 and x.state = 'accepted'
		order by 5 desc limit 50`, holder)
	if err != nil {
		return nil, err
	}
	type row struct {
		m       tickets.MovedTicket
		product string
		version int
	}
	var list []row
	for rows.Next() {
		var r row
		var payout, price *int64
		var at *time.Time
		if err := rows.Scan(&r.m.TicketID, &r.m.EventID, &r.product, &r.m.Reason, &at, &payout, &price, &r.m.Currency, &r.version); err != nil {
			rows.Close()
			return nil, err
		}
		if at != nil {
			r.m.At = *at
		}
		r.m.PayoutMinor, r.m.PriceMinor = payout, price
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]tickets.MovedTicket, 0, len(list))
	for _, r := range list {
		if snap, err := s.Snaps.LoadVersion(ctx, r.m.EventID, r.version); err == nil && snap != nil {
			r.m.EventName = snap.Event.Name
			if r.m.Currency == "" {
				r.m.Currency = snap.Currency
			}
			if p := snap.Product(r.product); p != nil {
				r.m.ProductName = p.Name
			}
		}
		out = append(out, r.m)
	}
	return out, nil
}

var _ = apperr.New

var closedC = metrics.NewCounter("eps_resale_closed_total", "Resale listings withdrawn because resale closed or was switched off.")

// CloseSweep withdraws the listings of events whose resale has closed or was switched off (review
// 5): state closed, reason resale_closed (or resale_off), the ticket valid again for its seller
// with a "lifted" row the door syncs, and any waitlist allocation on it put back in line. A
// listing a buyer's live order holds is left until that order ends (a payment after the close is
// refunded by the sale's check). The worker runs it every 30 seconds; it returns how many it closed.
func (s *Service) CloseSweep(ctx context.Context) (int, error) {
	type ev struct{ org, id string }
	var evs []ev
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select organiser_id::text, event_id::text from sales.resale_listed_events(500)")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e ev
			if err := rows.Scan(&e.org, &e.id); err != nil {
				return err
			}
			evs = append(evs, e)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	n := 0
	var first error
	for _, e := range evs {
		live, rule, err := s.Policy(ctx, e.id)
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		p := OpenProblem(live, rule, s.now())
		if p == nil || p.Code == CodeNotOpen {
			continue
		}
		reason := "resale_closed"
		if p.Code == CodeOff {
			reason = "resale_off"
		}
		k, err := s.closeEvent(ctx, e.org, e.id, reason)
		n += k
		if err != nil {
			first = errors.Join(first, err)
		}
	}
	if n > 0 {
		closedC.Add(int64(n))
		s.log().Info("resale listings closed", "listings", n)
	}
	return n, first
}

func (s *Service) closeEvent(ctx context.Context, org, event, reason string) (int, error) {
	var ids []string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select ticket_id::text from sales.resale_listings where event_id = $1 and state = 'listed' order by created_at limit 500", event)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ticketID := range ids {
		closed := false
		err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			// Lock order: the ticket, then its listing.
			t, err := tickets.LoadTx(ctx, tx, ticketID, true)
			if err != nil {
				return err
			}
			var id string
			var order *string
			err = tx.QueryRow(ctx, "select id::text, order_id::text from sales.resale_listings where ticket_id = $1 and state = 'listed' for update", t.ID).Scan(&id, &order)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if held, err := heldBy(ctx, tx, order); err != nil || held != "" {
				return err
			}
			if _, err := tx.Exec(ctx, `update sales.resale_listings set state = 'closed', end_reason = $2, waitlist_pending = false, ended_at = now(), updated_at = now()
				where id = $1`, id, reason); err != nil {
				return err
			}
			// A waitlist allocation that had claimed it (no order yet) goes back in line.
			if _, err := tx.Exec(ctx, `update sales.waitlist_entries set state = 'waiting', listing_id = null, order_id = null, allocating_at = null, updated_at = now()
				where listing_id = $1 and state = 'allocating'`, id); err != nil {
				return err
			}
			if _, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "resale.closed", OrganiserID: org, EventID: event,
				Payload: map[string]any{"listingId": id, "ticketId": t.ID, "reason": reason}}); err != nil {
				return err
			}
			closed = true
			return liftTx(ctx, tx, t, reason)
		})
		if err != nil {
			return n, err
		}
		if closed {
			n++
		}
	}
	return n, nil
}
