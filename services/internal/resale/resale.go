// Package resale is face-value resale and free transfers of tickets (step 9, F6; design D1 to D5):
// the event's resale policy, listings capped at face value, buying a listing through the normal
// checkout (a resale order whose payment reissues the ticket to the buyer and pays the seller out
// to their EPS Wallet in the same transaction), and transfers to a friend by link or email.
//
// Lock order, everywhere: an order's row, then the ticket's, then a listing's or a transfer's, then
// the event's door-feed counter (tickets.FeedManyTx), so no two writers wait on each other in a
// cycle.
package resale

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// Problem codes.
const (
	CodeOff         = "EPS-RESALE-OFF"
	CodeNotOpen     = "EPS-RESALE-NOT-OPEN"
	CodeClosed      = "EPS-RESALE-CLOSED"
	CodePrice       = "EPS-RESALE-PRICE"
	CodeInstalments = "EPS-RESALE-INSTALMENTS"
	CodeBlocked     = "EPS-RESALE-BLOCKED"
	CodeHeld        = "EPS-RESALE-HELD"
	CodeGone        = "EPS-RESALE-GONE"
	CodeOwn         = "EPS-RESALE-OWN"
	CodeLiveOrder   = "EPS-RESALE-LIVE-ORDER"
	CodeSignIn      = "EPS-SIGN-IN"
	CodeNotListed   = "EPS-RESALE-NOT-LISTED"
	CodeXferUnknown = "EPS-TRANSFER-NOT-FOUND"
	CodeXferDone    = "EPS-TRANSFER-ACCEPTED"
	CodeXferEnded   = "EPS-TRANSFER-ENDED"
	CodeXferEmail   = "EPS-TRANSFER-EMAIL"
	CodeXferSelf    = "EPS-TRANSFER-SELF"
	CodeRateLimited = "EPS-RATE-LIMITED"
	CodeRehearsal   = "EPS-REHEARSAL"
)

// Caps checks a buyer's cap per person for one more ticket outside a sale moment's pass (the
// on-sale gate): the cap identity hashes to record on the order, the cap that applies (0: none),
// how many the person may still buy, and a refusal when the person is already at it.
type Caps interface {
	CapForOne(ctx context.Context, org, event string, b checkout.Buyer, maxPerAccount int) (identity string, capN, left int, err error)
}

// Service is resale and transfers.
type Service struct {
	Pool     *pgxpool.Pool
	Snaps    checkout.SnapshotSource
	Checkout *checkout.Service
	Tickets  *tickets.Service
	Caps     Caps
	Redis    *redis.Client
	// Secret keys the stored hashes of transfer recipients' emails and of client addresses.
	Secret []byte
	Log    *slog.Logger
	Now    func() time.Time
	// Listed is called after a listing commits that the waitlist has first call on (a nudge to
	// the allocator; the worker's loop is the backstop).
	Listed func(ctx context.Context, org, listingID string)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

var (
	listedC    = metrics.NewCounter("eps_resale_listed_total", "Tickets listed for resale.")
	delistedC  = metrics.NewCounter("eps_resale_withdrawn_total", "Resale listings withdrawn by their seller.")
	soldC      = metrics.NewCounter("eps_resale_sold_total", "Resale listings sold (ticket reissued, seller paid out).")
	refusedC   = metrics.NewCounter("eps_resale_refunded_total", "Resale payments refunded because the ticket could no longer change hands.")
	payoutC    = metrics.NewCounter("eps_resale_payout_minor_total", "Minor units paid out to sellers' EPS Wallets.")
	transferC  = metrics.NewCounter("eps_transfers_created_total", "Transfers created.")
	acceptedC  = metrics.NewCounter("eps_transfers_accepted_total", "Transfers accepted (ticket reissued).")
	cancelledC = metrics.NewCounter("eps_transfers_cancelled_total", "Transfers cancelled by their sender.")
	linkMissC  = metrics.NewCounter("eps_transfer_link_misses_total", "Transfer links that matched nothing.")
)

func problem(status int, code, msg string) *apperr.Problem {
	return apperr.New(status, code, msg, false)
}

func signIn() *apperr.Problem {
	return problem(http.StatusUnauthorized, CodeSignIn, "Sign in to your account to do this.")
}

// Policy is an event's resale policy from its live snapshot, with that snapshot.
func (s *Service) Policy(ctx context.Context, eventID string) (*snapshot.Snapshot, *snapshot.ResaleRule, error) {
	live, err := s.Snaps.Load(ctx, eventID)
	if errors.Is(err, snapshot.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return live, live.Rules.Resale, nil
}

// OpenProblem is why listing and transfers are not possible now (nil when they are).
func OpenProblem(live *snapshot.Snapshot, rule *snapshot.ResaleRule, now time.Time) *apperr.Problem {
	if live == nil || live.Rehearsal || rule == nil || !rule.Enabled {
		return problem(http.StatusConflict, CodeOff, "Resale and transfers are not available for this event.")
	}
	open, closes := rule.Open(now)
	if open {
		return nil
	}
	if !closes.IsZero() && !now.Before(closes) {
		return problem(http.StatusConflict, CodeClosed, "Resale and transfers have closed for this event.").With("closesAt", closes.UTC().Format(time.RFC3339))
	}
	p := problem(http.StatusConflict, CodeNotOpen, "Resale and transfers have not opened yet.")
	if rule.OpensAt != nil {
		p = p.With("opensAt", *rule.OpensAt)
	}
	return p
}

// FaceTx is a ticket's face value (design D1): what was paid for it all-in (its order line's unit
// price), plus any upgrade difference, without late check-in or upgrade fees.
func FaceTx(ctx context.Context, tx pgx.Tx, ticketID string) (int64, error) {
	var face int64
	err := tx.QueryRow(ctx, `select coalesce(t.face_minor, l.unit_all_in_minor) from sales.tickets t
		join sales.order_lines l on l.organiser_id = t.organiser_id and l.order_id = t.order_id and l.line_no = t.line_no where t.id = $1`, ticketID).Scan(&face)
	return face, err
}

// BlockedTx says why a ticket cannot be listed, transferred or upgraded now ("" when it can): it
// must be valid, held by an account, fully paid, not admitted at the door, not listed, not in a
// pending transfer or upgrade, and not a squad seat the leader covered and a friend may still claim.
func BlockedTx(ctx context.Context, tx pgx.Tx, t *tickets.Ticket, now time.Time) (string, error) {
	switch {
	case t.State == tickets.Cancelled:
		return "cancelled", nil
	case t.HolderKind != "account":
		return "guest", nil
	}
	var listed, pendingXfer, upgrade, admitted, cover bool
	var plan *string
	err := tx.QueryRow(ctx, `select
		exists (select 1 from sales.resale_listings l where l.ticket_id = $1 and l.state = 'listed'),
		exists (select 1 from sales.ticket_transfers x where x.ticket_id = $1 and x.state = 'pending' and x.expires_at > $3),
		exists (select 1 from sales.orders o where o.ticket_id = $1 and o.kind = 'upgrade' and o.state in ('held', 'paying', 'payment_failed')),
		exists (select 1 from sales.ticket_scans s where s.ticket_id = $1 and s.result = 'admitted'),
		exists (select 1 from sales.squad_seats q where q.order_id = $2 and q.covered and q.claimed_by is null),
		(select p.state from sales.instalment_plans p where p.order_id = $2)`, t.ID, t.OrderID, now).Scan(&listed, &pendingXfer, &upgrade, &admitted, &cover, &plan)
	if err != nil {
		return "", err
	}
	switch {
	case listed:
		return "listed", nil
	case t.State == tickets.Suspended:
		return "suspended", nil
	case plan != nil && *plan != "completed":
		return "instalments", nil
	case admitted:
		return "admitted", nil
	case pendingXfer:
		return "transfer_pending", nil
	case upgrade:
		return "upgrade_pending", nil
	case cover:
		return "squad_cover", nil
	}
	return "", nil
}

// BlockedProblem is the answer for a ticket BlockedTx refuses.
func BlockedProblem(reason string) *apperr.Problem {
	switch reason {
	case "instalments":
		return problem(http.StatusConflict, CodeInstalments, "Finish your instalments to resell this ticket.")
	case "guest":
		return signIn()
	case "cancelled":
		return problem(http.StatusConflict, tickets.CodeCancelled, "This ticket was cancelled.")
	}
	msgs := map[string]string{
		"listed":           "This ticket is listed for resale.",
		"suspended":        "This ticket is suspended.",
		"admitted":         "This ticket was already scanned at the door.",
		"transfer_pending": "This ticket has a transfer waiting to be accepted.",
		"upgrade_pending":  "This ticket has an upgrade in progress.",
		"squad_cover":      "A friend from your squad may still claim this ticket.",
		"currency":         "This ticket was bought in another currency.",
	}
	m := msgs[reason]
	if m == "" {
		m = "This ticket cannot change hands now."
	}
	return problem(http.StatusConflict, CodeBlocked, m).With("reason", reason)
}

// lockHeld reads and locks a ticket the account holds (others: not found; its previous holder:
// moved), with its event's live snapshot and resale policy.
func (s *Service) lockHeld(ctx context.Context, tx pgx.Tx, h tickets.Holder, ticketID string) (*tickets.Ticket, error) {
	t, err := tickets.LoadTx(ctx, tx, ticketID, true)
	if err != nil {
		return nil, err
	}
	if t.HolderID != h.ID {
		if t.PrevHolderID != nil && *t.PrevHolderID == h.ID {
			return nil, problem(http.StatusGone, tickets.CodeMoved, "This ticket has moved to someone else.")
		}
		return nil, problem(http.StatusNotFound, tickets.CodeNotFound, "Ticket not found.")
	}
	return t, nil
}
