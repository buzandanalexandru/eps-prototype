package resale

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
	"github.com/buzandanalexandru/eps-prototype/services/internal/wallet"
)

// ResaleFees is the wallet account kind of an organiser's resale fees.
const ResaleFees = "resale_fees"

// BuyRequest is a buyer's hold on a listing.
type BuyRequest struct {
	EventID   string
	ListingID string
	Locale    string
	// Waitlist is set by the allocator: the waitlist entry the order is for (it may take a listing
	// the waitlist has first call on; nobody else may).
	Waitlist    string
	CapIdentity string
	HoldFor     time.Duration
}

// Buy holds a listing for a signed-in buyer as a resale order of one ticket at the listing price,
// all-in (design D3), which the buyer pays through the normal checkout. Of two buyers racing for a
// listing, the listing's row lock lets one through; the other is told it is no longer available.
// The buyer's cap per person counts the ticket (checked here and again at payment).
func (s *Service) Buy(ctx context.Context, b checkout.Buyer, req BuyRequest) (*checkout.Order, error) {
	if b.Kind != "account" || b.ID == "" || b.Sim != nil {
		return nil, signIn()
	}
	if _, err := uuid.Parse(req.EventID); err != nil {
		return nil, problem(http.StatusBadRequest, "invalid_request", "eventId must be a uuid")
	}
	if _, err := uuid.Parse(req.ListingID); err != nil {
		return nil, problem(http.StatusNotFound, CodeGone, "This resale ticket is no longer available.")
	}
	live, rule, err := s.Policy(ctx, req.EventID)
	if err != nil {
		return nil, err
	}
	if live == nil || live.Rehearsal || rule == nil || !rule.Enabled {
		return nil, problem(http.StatusConflict, CodeOff, "Resale is not available for this event.")
	}
	org := live.OrganiserID
	identity, capN := req.CapIdentity, 0
	if s.Caps != nil {
		maxAcct := 0
		if live.Rules.MaxPerAccount != nil {
			maxAcct = *live.Rules.MaxPerAccount
		}
		id, c, _, err := s.Caps.CapForOne(ctx, org, req.EventID, b, maxAcct)
		if err != nil {
			return nil, err
		}
		if identity == "" {
			identity = id
		}
		capN = c
	}
	hold := req.HoldFor
	if hold <= 0 {
		hold = time.Duration(checkout.HoldMinutes(live.Rules)) * time.Minute
	}
	locale := req.Locale
	if locale != "en" {
		locale = "ro"
	}
	now := s.now()
	o := &checkout.Order{ID: uuid.NewString(), OrganiserID: org, EventID: req.EventID, SnapshotVersion: live.Version, BuyerKind: "account", BuyerID: b.ID,
		Locale: locale, Currency: live.Currency, State: checkout.Held, Draws: map[string]int64{}, HoldExpiresAt: now.Add(hold).Truncate(time.Millisecond),
		PayPlan: "full", Answers: map[string]any{}, CreatedAt: now, Kind: checkout.KindResale}
	o.HoldRef = o.ID
	o.HoldBaseExpiresAt = o.HoldExpiresAt
	if b.Email != "" {
		e := b.Email
		o.BuyerEmail = &e
	}
	if identity != "" && capN > 0 {
		one := 1
		o.CapIdentity, o.CapPerPerson, o.CapTickets = &identity, &capN, &one
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ticketID, product, seller, state string
		var instance, order *string
		var gen int
		var price, face int64
		var pending bool
		err := tx.QueryRow(ctx, `select ticket_id::text, generation, product_id::text, instance_id, seller_id, state, price_minor, face_minor, waitlist_pending, order_id::text
			from sales.resale_listings where id = $1 and event_id = $2 for update`, req.ListingID, req.EventID).Scan(&ticketID, &gen, &product, &instance, &seller, &state, &price, &face, &pending, &order)
		if errors.Is(err, pgx.ErrNoRows) {
			return problem(http.StatusNotFound, CodeGone, "This resale ticket is no longer available.")
		}
		if err != nil {
			return err
		}
		if state != "listed" || (pending && req.Waitlist == "") {
			return problem(http.StatusConflict, CodeGone, "This resale ticket is no longer available.")
		}
		if seller == b.ID {
			return problem(http.StatusConflict, CodeOwn, "This is your own ticket.")
		}
		if held, err := heldBy(ctx, tx, order); err != nil {
			return err
		} else if held != "" {
			return problem(http.StatusConflict, CodeGone, "Someone else is buying this ticket right now.").With("retryable", true)
		}
		o.TicketID, o.ListingID = &ticketID, &req.ListingID
		o.TotalMinor, o.FaceMinor = price, price
		o.Lines = []checkout.Line{{LineNo: 1, ProductID: product, Qty: 1, Instance: instance, UnitAllInMinor: price, UnitFaceMinor: price}}
		if err := checkout.InsertOrderTx(ctx, tx, o, "resale hold"); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" && pe.ConstraintName == "orders_one_live_per_buyer" {
				return problem(http.StatusConflict, CodeLiveOrder, "Finish or cancel your other order for this event first.")
			}
			return err
		}
		_, err = tx.Exec(ctx, "update sales.resale_listings set order_id = $2, updated_at = now() where id = $1", req.ListingID, o.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Checkout.GetIn(ctx, org, o.ID)
}

// Special completes resale orders inside checkout.Complete (design D3): the ticket reissued to the
// buyer with a new code and cleared name, the seller's code revoked, the listing sold and the
// seller paid out, all in the paid transaction.
type Special struct{ S *Service }

type listingRow struct {
	id, ticket, seller, currency, state string
	gen                                 int
	price, fee                          int64
	order                               *string
}

func lockListingTx(ctx context.Context, tx pgx.Tx, id string) (*listingRow, error) {
	var l listingRow
	err := tx.QueryRow(ctx, `select id::text, ticket_id::text, seller_id, currency, state, generation, price_minor, fee_minor, order_id::text
		from sales.resale_listings where id = $1 for update`, id).Scan(&l.id, &l.ticket, &l.seller, &l.currency, &l.state, &l.gen, &l.price, &l.fee, &l.order)
	return &l, err
}

// CheckTx locks the ticket, then the listing, and says whether the sale can still complete: the
// listing is still listed and not held by another live order, and the ticket is still the
// seller's, at the listed generation, never admitted at the door.
func (sp Special) CheckTx(ctx context.Context, tx pgx.Tx, o *checkout.Order) (bool, string, error) {
	if o.TicketID == nil || o.ListingID == nil {
		return false, CodeGone, nil
	}
	t, err := tickets.LoadTx(ctx, tx, *o.TicketID, true)
	if err != nil {
		return false, "", err
	}
	l, err := lockListingTx(ctx, tx, *o.ListingID)
	if err != nil {
		return false, "", err
	}
	if l.state != "listed" || l.ticket != t.ID || t.Generation != l.gen || t.HolderID != l.seller || t.State == tickets.Cancelled || l.price != o.TotalMinor {
		refusedC.Inc()
		return false, CodeGone, nil
	}
	if l.order != nil && *l.order != o.ID {
		if held, err := heldBy(ctx, tx, l.order); err != nil {
			return false, "", err
		} else if held != "" {
			refusedC.Inc()
			return false, CodeGone, nil // a late payment, and another buyer holds it now
		}
	}
	var admitted bool
	if err := tx.QueryRow(ctx, "select exists (select 1 from sales.ticket_scans where ticket_id = $1 and result = 'admitted')", t.ID).Scan(&admitted); err != nil {
		return false, "", err
	}
	if admitted {
		refusedC.Inc()
		return false, CodeGone, nil
	}
	return true, "", nil
}

// ApplyTx reissues the ticket to the buyer, marks the listing sold and posts the payout: the
// buyer's payment from the provider's clearing account, the listing price minus the fee to the
// seller's EPS Wallet and the fee to the organiser's resale fee account (the entry balances to
// zero). The order is then issued with the reissued ticket.
func (sp Special) ApplyTx(ctx context.Context, tx pgx.Tx, o *checkout.Order, ref string) error {
	l, err := lockListingTx(ctx, tx, *o.ListingID)
	if err != nil {
		return err
	}
	gen, err := tickets.ReissueTx(ctx, tx, l.ticket, l.gen, tickets.Change{Reason: "resold", HolderKind: "account", HolderID: o.BuyerID, ClearName: true, Revalidate: true})
	if err != nil {
		return err
	}
	provider, err := providerOf(ctx, tx, o, ref)
	if err != nil {
		return err
	}
	entry, err := PayoutTx(ctx, tx, o.OrganiserID, l.id, l.seller, provider, l.currency, l.price, l.fee)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update sales.resale_listings set state = 'sold', order_id = $2, sold_order_id = $2, buyer_id = $3, payout_entry_id = $4::uuid,
		ended_at = now(), updated_at = now(), waitlist_pending = false where id = $1`, l.id, o.ID, o.BuyerID, entry); err != nil {
		return err
	}
	if _, _, err := checkout.Transition(ctx, tx, o.ID, checkout.Issued, "resale ticket reissued to the buyer", ""); err != nil {
		return err
	}
	if _, err := outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "order.issued", OrganiserID: o.OrganiserID, EventID: o.EventID,
		Payload: map[string]any{"orderId": o.ID, "eventId": o.EventID, "snapshotVersion": o.SnapshotVersion, "ticketIds": []string{l.ticket}}}); err != nil {
		return err
	}
	_, err = outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "resale.sold", OrganiserID: o.OrganiserID, EventID: o.EventID,
		Payload: map[string]any{"listingId": l.id, "ticketId": l.ticket, "orderId": o.ID, "generation": gen, "priceMinor": l.price, "feeMinor": l.fee, "currency": l.currency}})
	return err
}

// After counts the sale.
func (sp Special) After(ctx context.Context, o *checkout.Order) {
	soldC.Inc()
	payoutC.Add(o.TotalMinor)
	sp.S.log().Info("resale sold", "organiser", o.OrganiserID, "order", o.ID)
}

// providerOf is the provider whose clearing account received the buyer's payment: the succeeded
// attempt's (ref is its id), or a waitlist capture's (ref wl:<entry>).
func providerOf(ctx context.Context, tx pgx.Tx, o *checkout.Order, ref string) (string, error) {
	var p string
	if _, err := uuid.Parse(ref); err == nil {
		err := tx.QueryRow(ctx, "select provider from sales.payment_attempts where id = $1 and order_id = $2", ref, o.ID).Scan(&p)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	err := tx.QueryRow(ctx, "select provider from sales.waitlist_entries where order_id = $1 order by updated_at desc limit 1", o.ID).Scan(&p)
	if errors.Is(err, pgx.ErrNoRows) {
		return "a", nil // a test payment without a provider (the clearing account of provider A)
	}
	return p, err
}

// PayoutTx posts a resale's payout (design D3, O6) as one balanced ledger entry: -price on the
// provider's clearing account, +(price - fee) on the seller's EPS Wallet, +fee on the organiser's
// resale fee account. It returns the entry id.
func PayoutTx(ctx context.Context, tx pgx.Tx, org, listingID, seller, provider, currency string, price, fee int64) (string, error) {
	clearing, err := wallet.AccountTx(ctx, tx, org, wallet.PSPClearing, provider, currency)
	if err != nil {
		return "", err
	}
	bal, err := wallet.AccountTx(ctx, tx, org, wallet.FanBalance, seller, currency)
	if err != nil {
		return "", err
	}
	lines := []wallet.Line{{AccountID: clearing, AmountMinor: -price}, {AccountID: bal, AmountMinor: price - fee}}
	if fee > 0 {
		fees, err := wallet.AccountTx(ctx, tx, org, ResaleFees, org, currency)
		if err != nil {
			return "", err
		}
		lines = append(lines, wallet.Line{AccountID: fees, AmountMinor: fee})
	}
	return wallet.PostTx(ctx, tx, org, "resale_payout", listingID, "face-value resale payout (simulated)", currency, lines)
}
