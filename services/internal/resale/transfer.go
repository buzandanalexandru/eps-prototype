package resale

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
	"github.com/buzandanalexandru/eps-prototype/services/internal/tickets"
)

// TransferLife is the longest a transfer link stays open (it also ends when resale closes).
const TransferLife = 7 * 24 * time.Hour

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

// Transfer is a transfer as its sender sees it; Token (the link) is returned once, when made.
type Transfer struct {
	ID        string    `json:"id"`
	TicketID  string    `json:"ticketId"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expiresAt"`
	Hint      *string   `json:"recipientHint,omitempty"`
	Token     string    `json:"token,omitempty"`
}

// TransferView is what a transfer link shows: the event and product, never the sender or anyone's
// personal data.
type TransferView struct {
	State       string        `json:"state"`
	EventID     string        `json:"eventId"`
	OrganiserID string        `json:"organiserId"`
	BrandID     string        `json:"brandId"`
	EventName   snapshot.L10n `json:"eventName"`
	ProductName snapshot.L10n `json:"productName"`
	StartsAt    string        `json:"startsAt"`
	ExpiresAt   time.Time     `json:"expiresAt"`
	ForEmail    bool          `json:"forEmail"`
	TicketID    *string       `json:"ticketId,omitempty"`
}

func hashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

// normEmail is an email as accounts compare it (trimmed, lower case).
func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

var emailPattern = regexp.MustCompile(`^[^@\s<>]{1,64}@[^@\s<>]{1,190}\.[^@\s<>]{2,63}$`)

func (s *Service) emailHash(org, email string) string {
	return tickets.TransferRecipientHash(s.Secret, org, normEmail(email))
}

// mask shows a recipient's email to its sender as a•••@example.com.
func mask(email string) string {
	local, domain, _ := strings.Cut(normEmail(email), "@")
	if local == "" {
		return "•••@" + domain
	}
	return string([]rune(local)[:1]) + "•••@" + domain
}

// CreateTransfer starts a free transfer of a ticket the account holds (design D4): a 128-bit link
// token (only its SHA-256 is kept), optionally for one email address (only a keyed hash of it is
// kept, so only that verified email can accept). It stays pending until accepted, cancelled, or
// it expires (7 days, and never after resale closes). The ticket stays the sender's meanwhile.
func (s *Service) CreateTransfer(ctx context.Context, h tickets.Holder, ticketID, email string) (*Transfer, error) {
	if h.Kind != "account" {
		return nil, signIn()
	}
	email = normEmail(email)
	if email != "" && !emailPattern.MatchString(email) {
		return nil, problem(http.StatusUnprocessableEntity, "invalid_request", "Enter a valid email address, or leave it empty for a link.")
	}
	org, err := s.Tickets.OrganiserOf(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	var out *Transfer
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
		if err := transferLimitTx(ctx, tx, t.ID); err != nil {
			return err
		}
		// A pending transfer that ran out is closed first (the one-pending index).
		if _, err := tx.Exec(ctx, "update sales.ticket_transfers set state = 'expired', ended_at = now() where ticket_id = $1 and state = 'pending' and expires_at <= $2", t.ID, now); err != nil {
			return err
		}
		_, closes := rule.Open(now)
		exp := now.Add(TransferLife)
		if !closes.IsZero() && closes.Before(exp) {
			exp = closes
		}
		x := &Transfer{ID: uuid.NewString(), TicketID: t.ID, State: "pending", ExpiresAt: exp.UTC().Truncate(time.Second), Token: token}
		var rh, hint *string
		if email != "" {
			v, m := s.emailHash(org, email), mask(email)
			rh, hint = &v, &m
			x.Hint = hint
		}
		if _, err := tx.Exec(ctx, `insert into sales.ticket_transfers (id, organiser_id, event_id, ticket_id, generation, sender_id, token_hash, recipient_hash, recipient_hint, state, expires_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending', $10)`, x.ID, org, t.EventID, t.ID, t.Generation, h.ID, hashToken(token), rh, hint, x.ExpiresAt); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				return BlockedProblem("transfer_pending")
			}
			return err
		}
		out = x
		return nil
	})
	if err == nil {
		transferC.Inc()
	}
	return out, err
}

// CancelTransfer cancels the account's pending transfer of a ticket: its link stops working and
// the ticket stays with the sender unchanged.
func (s *Service) CancelTransfer(ctx context.Context, h tickets.Holder, ticketID string) error {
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
		tag, err := tx.Exec(ctx, "update sales.ticket_transfers set state = 'cancelled', ended_at = now() where ticket_id = $1 and state = 'pending' and sender_id = $2", t.ID, h.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return problem(http.StatusConflict, CodeXferEnded, "There is no pending transfer for this ticket.")
		}
		return nil
	})
	if err == nil {
		cancelledC.Inc()
	}
	return err
}

// missAllowed limits unknown transfer tokens per client (20 a minute), like squad links: signed
// in or not (an anonymous caller is keyed by its connection address; review 20), failing closed
// when the counter cannot be read.
func (s *Service) missAllowed(ctx context.Context, client string) bool {
	if s.Redis == nil {
		return true
	}
	if client == "" {
		client = "unknown"
	}
	m := hmac.New(sha256.New, s.Secret)
	m.Write([]byte("transfer-miss|" + client))
	k, err := redisx.PlatformKey("xfer-miss", hex.EncodeToString(m.Sum(nil))[:24], time.Now().UTC().Format("200601021504"))
	if err != nil {
		return false
	}
	n, err := s.Redis.Incr(ctx, k).Result()
	if err != nil {
		s.log().Warn("transfer miss counter unavailable; refusing", "error", err.Error())
		return false
	}
	if n == 1 {
		s.Redis.Expire(ctx, k, 2*time.Minute)
	}
	return n <= 20
}

func (s *Service) transferByToken(ctx context.Context, token, client string) (string, string, error) {
	if !tokenPattern.MatchString(token) {
		linkMissC.Inc()
		return "", "", problem(http.StatusNotFound, CodeXferUnknown, "This transfer link is not valid.")
	}
	var org, id string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select organiser_id::text, transfer_id::text from sales.transfer_by_token($1)", hashToken(token)).Scan(&org, &id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		linkMissC.Inc()
		if !s.missAllowed(ctx, client) {
			return "", "", problem(http.StatusTooManyRequests, CodeRateLimited, "Too many attempts. Wait a minute.")
		}
		return "", "", problem(http.StatusNotFound, CodeXferUnknown, "This transfer link is not valid.")
	}
	return org, id, err
}

type transferRow struct {
	id, event, ticket, sender, state string
	gen                              int
	recipient                        *string
	expires                          time.Time
	acceptedBy                       *string
}

func loadTransferTx(ctx context.Context, tx pgx.Tx, id string, lock bool) (*transferRow, error) {
	q := `select id::text, event_id::text, ticket_id::text, sender_id, state, generation, recipient_hash, expires_at, accepted_by from sales.ticket_transfers where id = $1`
	if lock {
		q += " for update"
	}
	var x transferRow
	err := tx.QueryRow(ctx, q, id).Scan(&x.id, &x.event, &x.ticket, &x.sender, &x.state, &x.gen, &x.recipient, &x.expires, &x.acceptedBy)
	return &x, err
}

// ViewTransfer is what a transfer link shows. Opened again after it was accepted, it says so.
func (s *Service) ViewTransfer(ctx context.Context, token, client, caller string) (*TransferView, error) {
	org, id, err := s.transferByToken(ctx, token, client)
	if err != nil {
		return nil, err
	}
	var v *TransferView
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		x, err := loadTransferTx(ctx, tx, id, false)
		if err != nil {
			return err
		}
		t, err := tickets.LoadTx(ctx, tx, x.ticket, false)
		if err != nil {
			return err
		}
		v = &TransferView{State: x.state, EventID: x.event, OrganiserID: org, ExpiresAt: x.expires, ForEmail: x.recipient != nil}
		if x.state == "pending" && !x.expires.After(s.now()) {
			v.State = "expired"
		}
		if x.state == "accepted" && caller != "" && x.acceptedBy != nil && *x.acceptedBy == caller {
			v.TicketID = &x.ticket
		}
		if snap, err := s.Snaps.LoadVersion(ctx, t.EventID, t.SnapshotVersion); err == nil && snap != nil {
			v.EventName, v.StartsAt, v.BrandID = snap.Event.Name, snap.Event.StartsAt, snap.BrandID
			if p := snap.Product(t.ProductID); p != nil {
				v.ProductName = p.Name
			}
		}
		return nil
	})
	return v, err
}

// AcceptTransfer gives the ticket to the signed-in friend (design D4): reissued at a new
// generation with its name cleared, so the sender's code is revoked at once; the transfer is then
// accepted. A link for an email only works for an account with that verified email.
func (s *Service) AcceptTransfer(ctx context.Context, b checkout.Buyer, token, client string) (*TransferView, error) {
	if b.Kind != "account" || b.ID == "" || b.Sim != nil {
		return nil, signIn()
	}
	org, id, err := s.transferByToken(ctx, token, client)
	if err != nil {
		return nil, err
	}
	// Review 31: the recipient's cap per person applies (one at the cap is refused).
	if s.Caps != nil {
		var event string
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select event_id::text from sales.ticket_transfers where id = $1", id).Scan(&event)
		}); err != nil {
			return nil, err
		}
		if live, err := s.Snaps.Load(ctx, event); err == nil && live != nil {
			maxAcct := 0
			if live.Rules.MaxPerAccount != nil {
				maxAcct = *live.Rules.MaxPerAccount
			}
			if _, _, _, err := s.Caps.CapForOne(ctx, org, event, b, maxAcct); err != nil {
				return nil, err
			}
		}
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		peek, err := loadTransferTx(ctx, tx, id, false)
		if err != nil {
			return err
		}
		// Ticket first, then the transfer (the lock order).
		t, err := tickets.LoadTx(ctx, tx, peek.ticket, true)
		if err != nil {
			return err
		}
		x, err := loadTransferTx(ctx, tx, id, true)
		if err != nil {
			return err
		}
		now := s.now()
		switch {
		case x.state == "accepted":
			return problem(http.StatusGone, CodeXferDone, "This ticket has already been accepted.")
		case x.state != "pending" || !x.expires.After(now):
			return problem(http.StatusGone, CodeXferEnded, "This transfer has ended.")
		case x.sender == b.ID:
			return problem(http.StatusConflict, CodeXferSelf, "This is your own ticket.")
		case x.recipient != nil && (b.Email == "" || s.emailHash(org, b.Email) != *x.recipient):
			return problem(http.StatusForbidden, CodeXferEmail, "This transfer is for another email address. Sign in with the address it was sent to.")
		}
		live, rule, err := s.Policy(ctx, t.EventID)
		if err != nil {
			return err
		}
		if p := OpenProblem(live, rule, now); p != nil {
			return p
		}
		if t.HolderID != x.sender || t.Generation != x.gen || t.State != tickets.Valid {
			return problem(http.StatusGone, CodeXferEnded, "This transfer has ended.")
		}
		if err := transferLimitTx(ctx, tx, t.ID); err != nil {
			return err
		}
		var admitted bool
		if err := tx.QueryRow(ctx, "select exists (select 1 from sales.ticket_scans where ticket_id = $1 and result = 'admitted')", t.ID).Scan(&admitted); err != nil {
			return err
		}
		if admitted {
			return BlockedProblem("admitted")
		}
		gen, err := tickets.ReissueTx(ctx, tx, t.ID, t.Generation, tickets.Change{Reason: "transferred", HolderKind: "account", HolderID: b.ID, ClearName: true})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "update sales.ticket_transfers set state = 'accepted', accepted_by = $2, ended_at = now() where id = $1", x.id, b.ID); err != nil {
			return err
		}
		_, err = outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "ticket.transferred", OrganiserID: org, EventID: t.EventID,
			Payload: map[string]any{"transferId": x.id, "ticketId": t.ID, "generation": gen}})
		return err
	})
	if err != nil {
		return nil, err
	}
	acceptedC.Inc()
	s.log().Info("transfer accepted", "organiser", org, "transfer", id)
	return s.ViewTransfer(ctx, token, client, b.ID)
}

// MaxTransfers is how many times one ticket may be transferred (review 31: a ticket passed round a
// ring of accounts is a resale outside the face-value market).
const MaxTransfers = 3

// CodeXferLimit refuses a transfer of a ticket already transferred MaxTransfers times.
const CodeXferLimit = "EPS-TRANSFER-LIMIT"

func transferLimitTx(ctx context.Context, tx pgx.Tx, ticketID string) error {
	var n int
	if err := tx.QueryRow(ctx, "select count(*) from sales.ticket_transfers where ticket_id = $1 and state = 'accepted'", ticketID).Scan(&n); err != nil {
		return err
	}
	if n >= MaxTransfers {
		return problem(http.StatusConflict, CodeXferLimit, "This ticket has been transferred the most times allowed.").With("max", MaxTransfers)
	}
	return nil
}
