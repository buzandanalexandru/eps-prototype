// Package lottery is the pre-registration and lottery sale (step 9, E9; design D7 and D8, Thin): an
// organiser opens a lottery for a product with a registration window, the tickets to allocate and
// a maximum per person; its seed's SHA-256 is published when it is made, so the seed is fixed
// before anyone registers. Fans register once per person (account and verified email). After the
// window, the worker seals the registration list (its SHA-256 is published before the seed is), and
// the organiser draws once: each registration's rank is HMAC-SHA256(seed, entry), where the entry
// is SHA-256(lottery id | account id), a value the server cannot pick per lottery; registrations
// flagged as likely bots come after all others, and the seed and the ordered list are published so
// anyone can recompute it. Winners get a single-use access code bound to their
// account, for their quantity and a purchase window; the product is sold only with such a code
// while the lottery is on. Unused codes' tickets go to the next ranked registrants with Draw next;
// ending the lottery puts the product back on normal sale.
package lottery

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/botdefence"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/resale"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Problem codes.
const (
	CodeNotFound     = "EPS-LOTTERY-NOT-FOUND"
	CodeInvalid      = "invalid_request"
	CodeNotOpen      = "EPS-LOTTERY-NOT-OPEN"
	CodeClosed       = "EPS-LOTTERY-CLOSED"
	CodeRegistered   = "EPS-LOTTERY-REGISTERED"
	CodeNeedsEmail   = "EPS-LOTTERY-VERIFIED-EMAIL"
	CodeNotDrawn     = "EPS-LOTTERY-NOT-DRAWN"
	CodeTooEarly     = "EPS-LOTTERY-STILL-OPEN"
	CodeCodeRequired = "EPS-LOTTERY-CODE-REQUIRED"
	CodeCodeInvalid  = "EPS-LOTTERY-CODE-INVALID"
	CodeCodeInUse    = "EPS-LOTTERY-CODE-IN-USE"
	CodeEnded        = "EPS-LOTTERY-ENDED"
	CodeRehearsal    = "EPS-REHEARSAL"
	CodeOverlap      = "EPS-LOTTERY-OVERLAP"
	CodeSealing      = "EPS-LOTTERY-SEALING"
)

// PageSize is how many entries one page of the published order holds.
const PageSize = 1000

// drawBatch is how many registrations one update statement of the draw writes.
const drawBatch = 5000

// FlagAfter: more registrations than this from one client address are flagged (ranked last).
const FlagAfter = 3

var (
	registeredC = metrics.NewCounter("eps_lottery_registrations_total", "Lottery registrations.")
	sealedC     = metrics.NewCounter("eps_lottery_sealed_total", "Lottery registration lists sealed (hash published before the draw).")
	drawsC      = metrics.NewCounter("eps_lottery_draws_total", "Lottery draws run (once per lottery).")
	codesC      = metrics.NewCounter("eps_lottery_codes_issued_total", "Lottery access codes given to winners.")
	redeemedC   = metrics.NewCounter("eps_lottery_codes_redeemed_total", "Lottery access codes used for a hold.")
)

// Service is lottery sales.
type Service struct {
	Pool  *pgxpool.Pool
	Snaps checkout.SnapshotSource
	Caps  resale.Caps
	// Checkout prices the product shown (a ladder by sales counts what was sold); optional.
	Checkout *checkout.Service
	// CodeKey derives winners' access codes (from ORDER_LINK_KEY: no new secret); Secret keys the
	// stored email and client hashes.
	CodeKey []byte
	Secret  []byte
	Log     *slog.Logger
	Now     func() time.Time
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

func problem(status int, code, msg string) *apperr.Problem {
	return apperr.New(status, code, msg, false)
}

// Lottery is a lottery sale moment. Seed and Order are set only after the draw.
type Lottery struct {
	ID            string        `json:"id"`
	OrganiserID   string        `json:"organiserId"`
	EventID       string        `json:"eventId"`
	ProductID     string        `json:"productId"`
	Instance      *string       `json:"instance,omitempty"`
	ProductName   snapshot.L10n `json:"productName"`
	EventName     snapshot.L10n `json:"eventName"`
	BrandID       string        `json:"brandId"`
	Name          string        `json:"name"`
	OpensAt       time.Time     `json:"opensAt"`
	ClosesAt      time.Time     `json:"closesAt"`
	Tickets       int           `json:"tickets"`
	MaxPerPerson  int           `json:"maxPerPerson"`
	PurchaseHours int           `json:"purchaseHours"`
	Commitment    string        `json:"commitment"`
	State         string        `json:"state"` // upcoming | open | closed | drawn | ended
	Registrations int           `json:"registrations"`
	// RegistrationsHash is the sealed list's SHA-256 (entry:qty:flag lines sorted by entry),
	// published once registration closed and before the draw.
	RegistrationsHash *string    `json:"registrationsHash,omitempty"`
	SealedAt          *time.Time `json:"sealedAt,omitempty"`
	// Redeemed and Expired count winners' codes used for a paid order, and codes that ran out
	// unused (the organiser's view: Draw next is useful when Expired > 0).
	Redeemed     int           `json:"redeemed"`
	Expired      int           `json:"expired"`
	DrawnAt      *time.Time    `json:"drawnAt,omitempty"`
	Seed         *string       `json:"seed,omitempty"`
	Winners      *int          `json:"winners,omitempty"`
	Mine         *Registration `json:"mine,omitempty"`
	ServerTime   time.Time     `json:"serverTime"`
	Currency     string        `json:"currency"`
	PriceMinor   int64         `json:"priceMinor"`
	EventVersion int           `json:"eventVersion"`
}

// Registration is a fan's own registration (only they see it, with their code while it is valid).
type Registration struct {
	ID string `json:"id"`
	// Entry is the fan's public registration id (in the published order): SHA-256(lottery id |
	// account id), which they can recompute.
	Entry         string     `json:"entry"`
	Qty           int        `json:"qty"`
	Position      *int       `json:"position,omitempty"`
	Won           *bool      `json:"won,omitempty"`
	Code          *string    `json:"code,omitempty"`
	CodeExpiresAt *time.Time `json:"codeExpiresAt,omitempty"`
	CodeUsed      bool       `json:"codeUsed"`
	OrderID       *string    `json:"orderId,omitempty"`
}

// CreateRequest makes a lottery.
type CreateRequest struct {
	ProductID     string
	Instance      string
	Name          string
	OpensAt       time.Time
	ClosesAt      time.Time
	Tickets       int
	MaxPerPerson  int
	PurchaseHours int
}

// Create makes a lottery for a product of an event on sale (never a rehearsal), with a fresh
// 32-byte seed whose SHA-256 is its published commitment.
func (s *Service) Create(ctx context.Context, org, eventID, by string, req CreateRequest) (*Lottery, error) {
	live, err := s.Snaps.Load(ctx, eventID)
	if errors.Is(err, snapshot.ErrNotFound) || (err == nil && live.OrganiserID != org) {
		return nil, problem(http.StatusNotFound, CodeNotFound, "This event is not on sale.")
	}
	if err != nil {
		return nil, err
	}
	if live.Rehearsal {
		return nil, problem(http.StatusConflict, CodeRehearsal, "A rehearsal has no lotteries.")
	}
	p := live.Product(req.ProductID)
	switch {
	case p == nil || !p.Visible || p.Type == "add_on":
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Pick a ticket product of this event.")
	case strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 80:
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Give the lottery a name (at most 80 characters).")
	case !req.ClosesAt.After(req.OpensAt):
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Registration must close after it opens.")
	case req.Tickets < 1 || req.Tickets > 1_000_000:
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Tickets to allocate: 1 to 1,000,000.")
	case req.MaxPerPerson < 1 || req.MaxPerPerson > 10:
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Maximum per person: 1 to 10.")
	}
	if req.PurchaseHours == 0 {
		req.PurchaseHours = 48
	}
	if req.PurchaseHours < 1 || req.PurchaseHours > 336 {
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Purchase window: 1 to 336 hours.")
	}
	if _, err := checkout.DrawsOf(live, p, req.Instance); err != nil {
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, err.Error())
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(seed)
	id := uuid.NewString()
	var inst *string
	if req.Instance != "" {
		inst = &req.Instance
	}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		// One live lottery per product and day (review 9): one for the whole product excludes any
		// other on it. Creations for a product take turns.
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended('eps-lottery|' || $1 || '|' || $2, 0))", eventID, req.ProductID); err != nil {
			return err
		}
		var overlap bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from sales.lottery_moments where event_id = $1 and product_id = $2 and state <> 'ended'
			and (instance_id is null or $3::text is null or instance_id = $3))`, eventID, req.ProductID, inst).Scan(&overlap); err != nil {
			return err
		}
		if overlap {
			return problem(http.StatusConflict, CodeOverlap, "This product already has a lottery for these days: end it first.")
		}
		_, err := tx.Exec(ctx, `insert into sales.lottery_moments (id, organiser_id, event_id, product_id, instance_id, name, opens_at, closes_at, tickets, max_per_person,
			purchase_hours, seed, commitment, state, created_by) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'open', $14)`,
			id, org, eventID, req.ProductID, inst, strings.TrimSpace(req.Name), req.OpensAt, req.ClosesAt, req.Tickets, req.MaxPerPerson, req.PurchaseHours, seed, hex.EncodeToString(sum[:]), by)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log().Info("lottery created", "organiser", org, "lottery", id, "product", req.ProductID, "tickets", req.Tickets)
	return s.get(ctx, org, id, "")
}

// organiserOf finds a lottery's organiser by id.
func (s *Service) organiserOf(ctx context.Context, id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", problem(http.StatusNotFound, CodeNotFound, "Lottery not found.")
	}
	var org *string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select sales.lottery_organiser($1)::text", id).Scan(&org)
	})
	if err != nil {
		return "", err
	}
	if org == nil {
		return "", problem(http.StatusNotFound, CodeNotFound, "Lottery not found.")
	}
	return *org, nil
}

type row struct {
	l     Lottery
	seed  []byte
	state string
	next  int
}

func loadTx(ctx context.Context, tx pgx.Tx, id string, lock bool) (*row, error) {
	q := `select id::text, organiser_id::text, event_id::text, product_id::text, instance_id, name, opens_at, closes_at, tickets, max_per_person, purchase_hours,
		seed, commitment, state, drawn_at, registrations, registrations_hash, sealed_at, next_position
		from sales.lottery_moments m where id = $1`
	if lock {
		q += " for update"
	}
	var r row
	err := tx.QueryRow(ctx, q, id).Scan(&r.l.ID, &r.l.OrganiserID, &r.l.EventID, &r.l.ProductID, &r.l.Instance, &r.l.Name, &r.l.OpensAt, &r.l.ClosesAt, &r.l.Tickets,
		&r.l.MaxPerPerson, &r.l.PurchaseHours, &r.seed, &r.l.Commitment, &r.state, &r.l.DrawnAt, &r.l.Registrations, &r.l.RegistrationsHash, &r.l.SealedAt, &r.next)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, problem(http.StatusNotFound, CodeNotFound, "Lottery not found.")
	}
	return &r, err
}

func (s *Service) publicState(r *row) string {
	now := s.now()
	switch {
	case r.state != "open":
		return r.state
	case now.Before(r.l.OpensAt):
		return "upcoming"
	case now.Before(r.l.ClosesAt):
		return "open"
	}
	return "closed"
}

// Code is a registration's access code: derived (HMAC with the code key), never stored in clear;
// 20 base32 characters (100 bits).
func (s *Service) Code(regID string) string {
	m := hmac.New(sha256.New, s.CodeKey)
	m.Write([]byte("eps-lottery-code|" + regID))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(m.Sum(nil))[:20]
}

func codeHash(code string) []byte {
	h := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return h[:]
}

func (s *Service) get(ctx context.Context, org, id, fan string) (*Lottery, error) {
	var out *Lottery
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		r, err := loadTx(ctx, tx, id, false)
		if err != nil {
			return err
		}
		l := r.l
		l.State = s.publicState(r)
		l.ServerTime = s.now().UTC()
		if r.state != "open" {
			seed := hex.EncodeToString(r.seed)
			l.Seed = &seed
			var w int
			if err := tx.QueryRow(ctx, `select count(*) filter (where r.won),
				count(*) filter (where r.won and o.state in ('paid', 'issued')),
				count(*) filter (where r.won and r.code_expires_at <= now() and coalesce(o.state, '') not in ('held', 'paying', 'payment_failed', 'paid', 'issued'))
				from sales.lottery_registrations r left join sales.orders o on o.id = r.code_order_id where r.lottery_id = $1 and r.won`, id).Scan(&w, &l.Redeemed, &l.Expired); err != nil {
				return err
			}
			l.Winners = &w
		}
		if fan != "" {
			var reg Registration
			var codeOrder *string
			var hasCode bool
			err := tx.QueryRow(ctx, `select id::text, entry_ref, coalesce(won_qty, qty), position, won, code_hash is not null, code_expires_at, code_order_id::text from sales.lottery_registrations
				where lottery_id = $1 and fan_id = $2`, id, fan).Scan(&reg.ID, &reg.Entry, &reg.Qty, &reg.Position, &reg.Won, &hasCode, &reg.CodeExpiresAt, &codeOrder)
			if err == nil {
				if codeOrder != nil {
					var st string
					if tx.QueryRow(ctx, "select state from sales.orders where id = $1", *codeOrder).Scan(&st) == nil {
						reg.CodeUsed = st == checkout.Paid || st == checkout.Issued
						reg.OrderID = codeOrder
					}
				}
				if hasCode && !reg.CodeUsed && reg.CodeExpiresAt != nil && reg.CodeExpiresAt.After(s.now()) && r.state == "drawn" {
					c := s.Code(reg.ID)
					reg.Code = &c
				}
				l.Mine = &reg
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		out = &l
		return nil
	})
	if err != nil {
		return nil, err
	}
	if snap, err := s.Snaps.Load(ctx, out.EventID); err == nil && snap != nil {
		out.EventName, out.BrandID, out.Currency, out.EventVersion = snap.Event.Name, snap.BrandID, snap.Currency, snap.Version
		if p := snap.Product(out.ProductID); p != nil {
			out.ProductName = p.Name
			if s.Checkout != nil {
				if st, err := s.Checkout.CurrentStep(ctx, snap, p, s.now()); err == nil {
					out.PriceMinor = st.AllInMinor
				}
			} else if len(p.PriceSteps) > 0 {
				out.PriceMinor = p.PriceSteps[snapshot.ActiveStep(p.PriceSteps, s.now(), 0)].AllInMinor
			}
		}
	}
	return out, nil
}

// Get is a lottery's public page, with the caller's own registration when signed in.
func (s *Service) Get(ctx context.Context, id string, b checkout.Buyer) (*Lottery, error) {
	org, err := s.organiserOf(ctx, id)
	if err != nil {
		return nil, err
	}
	fan := ""
	if b.Kind == "account" {
		fan = b.ID
	}
	return s.get(ctx, org, id, fan)
}

// List is an event's lotteries for its organiser.
func (s *Service) List(ctx context.Context, org, eventID string) ([]*Lottery, error) {
	var ids []string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select id::text from sales.lottery_moments where event_id = $1 order by created_at desc limit 50", eventID)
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
		return nil, err
	}
	out := []*Lottery{}
	for _, id := range ids {
		l, err := s.get(ctx, org, id, "")
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// OfOrganiser checks a lottery belongs to the organiser (Studio's actions).
func (s *Service) OfOrganiser(ctx context.Context, org, id string) error {
	o, err := s.organiserOf(ctx, id)
	if err != nil {
		return err
	}
	if o != org {
		return problem(http.StatusNotFound, CodeNotFound, "Lottery not found.")
	}
	return nil
}

// Register enters a signed-in fan with a verified email once (one per account and one per email)
// for up to the maximum per person and within their cap per person, during the window. A second
// registration is refused and the first one is returned.
func (s *Service) Register(ctx context.Context, b checkout.Buyer, id string, qty int, client string) (*Lottery, error) {
	if b.Kind != "account" || b.ID == "" || b.Sim != nil {
		return nil, problem(http.StatusUnauthorized, resale.CodeSignIn, "Sign in to your account to register.")
	}
	if strings.TrimSpace(b.Email) == "" {
		return nil, problem(http.StatusForbidden, CodeNeedsEmail, "Confirm your email address to register (one registration per person).")
	}
	org, err := s.organiserOf(ctx, id)
	if err != nil {
		return nil, err
	}
	var l *row
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		l, err = loadTx(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return nil, err
	}
	switch st := s.publicState(l); st {
	case "upcoming":
		return nil, problem(http.StatusConflict, CodeNotOpen, "Registration has not opened yet.").With("opensAt", l.l.OpensAt.UTC().Format(time.RFC3339))
	case "open":
	default:
		return nil, problem(http.StatusConflict, CodeClosed, "Registration has closed.").With("closesAt", l.l.ClosesAt.UTC().Format(time.RFC3339))
	}
	if qty < 1 || qty > l.l.MaxPerPerson {
		return nil, problem(http.StatusUnprocessableEntity, CodeInvalid, "Choose how many tickets, within the maximum per person.").With("max", l.l.MaxPerPerson)
	}
	if s.Caps != nil {
		live, err := s.Snaps.Load(ctx, l.l.EventID)
		if err != nil {
			return nil, err
		}
		maxAcct := 0
		if live.Rules.MaxPerAccount != nil {
			maxAcct = *live.Rules.MaxPerAccount
		}
		_, capN, left, err := s.Caps.CapForOne(ctx, org, l.l.EventID, b, maxAcct)
		if err != nil {
			return nil, err
		}
		if capN > 0 && qty > left {
			qty = left // registered for what the person can still buy
		}
	}
	// Review 10: one per person, whatever the spelling of their email (+tags, Gmail dots).
	emailHash := s.hash("lottery-email|" + id + "|" + botdefence.NormaliseEmail(b.Email))
	var clientHash *string
	if client != "" {
		v := s.hash("lottery-client|" + id + "|" + client)
		clientHash = &v
	}
	regID := uuid.NewString()
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		// Review 10: registrations from one client address take turns, and the moment's row is
		// locked, so the window and the seal see every registration (none lands after either).
		if clientHash != nil {
			if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended('eps-lottery-client|' || $1 || '|' || $2, 0))", id, *clientHash); err != nil {
				return err
			}
		}
		var open bool
		if err := tx.QueryRow(ctx, "select state = 'open' and sealed_at is null and opens_at <= now() and closes_at > now() from sales.lottery_moments where id = $1 for update", id).Scan(&open); err != nil {
			return err
		}
		if !open {
			return problem(http.StatusConflict, CodeClosed, "Registration has closed.").With("closesAt", l.l.ClosesAt.UTC().Format(time.RFC3339))
		}
		flagged := false
		if clientHash != nil {
			var n int
			if err := tx.QueryRow(ctx, "select count(*) from sales.lottery_registrations where lottery_id = $1 and client_hash = $2", id, *clientHash).Scan(&n); err != nil {
				return err
			}
			// More than FlagAfter from one address: all of them are flagged (ranked last).
			if flagged = n >= FlagAfter; flagged {
				if _, err := tx.Exec(ctx, "update sales.lottery_registrations set flagged = true where lottery_id = $1 and client_hash = $2 and not flagged", id, *clientHash); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `insert into sales.lottery_registrations (id, organiser_id, lottery_id, fan_id, entry_ref, email_hash, client_hash, qty, flagged)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, regID, org, id, b.ID, EntryRef(id, b.ID), emailHash, clientHash, qty, flagged)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "update sales.lottery_moments set registrations = registrations + 1 where id = $1", id)
		return err
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		cur, gerr := s.get(ctx, org, id, b.ID)
		if gerr != nil {
			return nil, gerr
		}
		p := problem(http.StatusConflict, CodeRegistered, "You are already registered for this lottery (one registration per person).")
		if cur.Mine != nil {
			p = p.With("registrationId", cur.Mine.ID).With("qty", cur.Mine.Qty)
		}
		return nil, p
	}
	if err != nil {
		return nil, err
	}
	registeredC.Inc()
	return s.get(ctx, org, id, b.ID)
}

func (s *Service) hash(v string) string {
	m := hmac.New(sha256.New, s.Secret)
	m.Write([]byte(v))
	return hex.EncodeToString(m.Sum(nil))
}

// EntryRef is a registration's public entry: hex(SHA-256(lottery id | account id)). The server
// cannot choose it per lottery (unlike a random registration id), so it cannot steer a rank; the
// fan can recompute their own.
func EntryRef(lotteryID, fanID string) string {
	h := sha256.Sum256([]byte(lotteryID + "|" + fanID))
	return hex.EncodeToString(h[:])
}

// Rank is an entry's rank in the draw: HMAC-SHA256(seed, entry) in hex (the published ranking:
// anyone with the seed and the entries recomputes the order).
func Rank(seed []byte, entry string) string {
	m := hmac.New(sha256.New, seed)
	m.Write([]byte(entry))
	return hex.EncodeToString(m.Sum(nil))
}

// Entry is one registration as the draw orders it (ID is the public entry).
type Entry struct {
	ID      string `json:"id"`
	Qty     int    `json:"qty"`
	Flagged bool   `json:"flagged"`
	Rank    string `json:"rank"`
}

// ListHash is the sealed registration list's SHA-256: one "entry:qty:flag" line per registration
// (flag 0 or 1), sorted by entry, each ending in a newline.
func ListHash(regs []Entry) string {
	cp := make([]Entry, len(regs))
	copy(cp, regs)
	sort.Slice(cp, func(i, j int) bool { return cp[i].ID < cp[j].ID })
	h := sha256.New()
	for _, e := range cp {
		f := "0"
		if e.Flagged {
			f = "1"
		}
		h.Write([]byte(e.ID + ":" + strconv.Itoa(e.Qty) + ":" + f + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Order sorts registrations as the draw does: not flagged before flagged, then by rank ascending.
func Order(seed []byte, regs []Entry) []Entry {
	out := make([]Entry, len(regs))
	copy(out, regs)
	for i := range out {
		out[i].Rank = Rank(seed, out[i].ID)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Flagged != out[j].Flagged {
			return !out[i].Flagged
		}
		return out[i].Rank < out[j].Rank
	})
	return out
}

// Seal fixes a lottery's registration list once its window closed (the worker runs SealDue every
// few seconds): its SHA-256 (ListHash) is stored and published before the seed, so the list cannot
// change once the seed is known. Sealing twice keeps the first hash.
func (s *Service) Seal(ctx context.Context, org, id string) (bool, error) {
	sealed := false
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, "select state = 'open' and sealed_at is null and closes_at <= now() from sales.lottery_moments where id = $1 for update", id).Scan(&ok); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return problem(http.StatusNotFound, CodeNotFound, "Lottery not found.")
			}
			return err
		}
		if !ok {
			return nil
		}
		regs, err := entriesTx(ctx, tx, id)
		if err != nil {
			return err
		}
		h := ListHash(regs)
		if _, err := tx.Exec(ctx, "update sales.lottery_moments set registrations_hash = $2, sealed_at = now(), registrations = $3 where id = $1", id, h, len(regs)); err != nil {
			return err
		}
		sealed = true
		return nil
	})
	if sealed {
		sealedC.Inc()
		s.log().Info("lottery sealed", "organiser", org, "lottery", id)
	}
	return sealed, err
}

// SealDue seals every lottery whose window closed (the worker, every 5 seconds).
func (s *Service) SealDue(ctx context.Context) (int, error) {
	type ref struct{ org, id string }
	var due []ref
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select organiser_id::text, lottery_id::text from sales.lotteries_to_seal(100)")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r ref
			if err := rows.Scan(&r.org, &r.id); err != nil {
				return err
			}
			due = append(due, r)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range due {
		ok, err := s.Seal(ctx, r.org, r.id)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

func entriesTx(ctx context.Context, tx pgx.Tx, id string) ([]Entry, error) {
	rows, err := tx.Query(ctx, "select entry_ref, qty, flagged from sales.lottery_registrations where lottery_id = $1", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Qty, &e.Flagged); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Draw runs the draw once, after the registration list was sealed: the published order, winners
// taken in it until the tickets are allocated (a winner gets at most what is left), each winner's
// access code valid for the purchase window. A second press returns the stored result. The
// registrations are written in batches (100,000 in a few seconds: TestDrawAtScale).
func (s *Service) Draw(ctx context.Context, org, id string) (*Lottery, error) {
	if err := s.OfOrganiser(ctx, org, id); err != nil {
		return nil, err
	}
	started := time.Now()
	var regsN, winners int
	drawn := false
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		l, err := loadTx(ctx, tx, id, true)
		if err != nil {
			return err
		}
		switch {
		case l.state != "open":
			return nil // drawn (or ended) before: the stored result stands
		case s.now().Before(l.l.ClosesAt):
			return problem(http.StatusConflict, CodeTooEarly, "Registration is still open.").With("closesAt", l.l.ClosesAt.UTC().Format(time.RFC3339))
		case l.l.SealedAt == nil:
			return apperr.New(http.StatusConflict, CodeSealing, "The registration list is being sealed: try again in a few seconds.", true)
		}
		rows, err := tx.Query(ctx, "select id::text, entry_ref, flagged, qty from sales.lottery_registrations where lottery_id = $1", id)
		if err != nil {
			return err
		}
		var regs []Entry
		regOf := map[string]string{}
		for rows.Next() {
			var e Entry
			var reg string
			if err := rows.Scan(&reg, &e.ID, &e.Flagged, &e.Qty); err != nil {
				rows.Close()
				return err
			}
			regs = append(regs, e)
			regOf[e.ID] = reg
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if h := ListHash(regs); l.l.RegistrationsHash == nil || h != *l.l.RegistrationsHash {
			return errors.New("lottery: the registrations changed after they were sealed")
		}
		ordered := Order(l.seed, regs)
		expires := s.now().Add(time.Duration(l.l.PurchaseHours) * time.Hour)
		left, last := l.l.Tickets, 0
		n := len(ordered)
		ids, ranks, wins, gives := make([]string, n), make([]string, n), make([]bool, n), make([]int32, n)
		positions := make([]int32, n)
		hashes := make([][]byte, n)
		for i, e := range ordered {
			reg := regOf[e.ID]
			ids[i], ranks[i], positions[i], gives[i] = reg, e.Rank, int32(i+1), int32(e.Qty)
			if left > 0 {
				g := min(left, e.Qty)
				left -= g
				wins[i], gives[i], last = true, int32(g), i+1
				hashes[i] = codeHash(s.Code(reg))
				winners++
			}
		}
		for from := 0; from < n; from += drawBatch {
			to := min(n, from+drawBatch)
			if _, err := tx.Exec(ctx, `update sales.lottery_registrations r set rank_hex = u.rank, position = u.pos, won = u.won, won_qty = case when u.won then u.qty end,
				code_hash = u.code, code_expires_at = case when u.won then $2::timestamptz end
				from unnest($1::uuid[], $3::text[], $4::int[], $5::bool[], $6::int[], $7::bytea[]) as u(id, rank, pos, won, qty, code)
				where r.id = u.id`, ids[from:to], expires, ranks[from:to], positions[from:to], wins[from:to], gives[from:to], hashes[from:to]); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "update sales.lottery_moments set state = 'drawn', drawn_at = now(), next_position = $2 where id = $1", id, last); err != nil {
			return err
		}
		regsN, drawn = n, true
		codesC.Add(int64(winners))
		drawsC.Inc()
		_, err = outbox.Write(ctx, tx, outbox.Event{Topic: outbox.TopicOrders, Type: "lottery.drawn", OrganiserID: org, EventID: l.l.EventID,
			Payload: map[string]any{"lotteryId": id, "registrations": n, "winners": winners}})
		return err
	})
	if err != nil {
		return nil, err
	}
	if drawn {
		s.log().Info("lottery drawn", "organiser", org, "lottery", id, "registrations", regsN, "winners", winners, "took_ms", time.Since(started).Milliseconds())
	}
	return s.get(ctx, org, id, "")
}

// DrawNext gives the tickets of expired, unused codes to the next registrants in the published
// order (continuing where the draw stopped). Tickets still promised are what winners paid for (the
// paid quantity of the order that used their code), and the full quantity of codes still valid or
// used by a live order (even one whose code ran out meanwhile). It returns the lottery with how
// many new winners.
func (s *Service) DrawNext(ctx context.Context, org, id string) (*Lottery, int, error) {
	if err := s.OfOrganiser(ctx, org, id); err != nil {
		return nil, 0, err
	}
	added, given := 0, 0
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		l, err := loadTx(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if l.state != "drawn" {
			return problem(http.StatusConflict, CodeNotDrawn, "Draw the lottery first (or it has ended).")
		}
		var promised int
		if err := tx.QueryRow(ctx, `select coalesce(sum(case
				when o.state in ('paid', 'issued') then (select coalesce(sum(ol.qty), 0) from sales.order_lines ol where ol.order_id = o.id and ol.product_id = $2)
				when o.state in ('held', 'paying', 'payment_failed') then r.won_qty
				when r.code_expires_at > now() then r.won_qty
				else 0 end), 0)
			from sales.lottery_registrations r left join sales.orders o on o.id = r.code_order_id
			where r.lottery_id = $1 and r.won`, id, l.l.ProductID).Scan(&promised); err != nil {
			return err
		}
		left := l.l.Tickets - promised
		if left <= 0 {
			return nil
		}
		rows, err := tx.Query(ctx, `select id::text, qty, position from sales.lottery_registrations where lottery_id = $1 and position > $2 and not coalesce(won, false)
			order by position limit 1000`, id, l.next)
		if err != nil {
			return err
		}
		type nx struct {
			id       string
			qty, pos int
		}
		var next []nx
		for rows.Next() {
			var x nx
			if err := rows.Scan(&x.id, &x.qty, &x.pos); err != nil {
				rows.Close()
				return err
			}
			next = append(next, x)
		}
		rows.Close()
		expires := s.now().Add(time.Duration(l.l.PurchaseHours) * time.Hour)
		last := -1
		for _, x := range next {
			if left <= 0 {
				break
			}
			g := min(left, x.qty)
			left -= g
			given += g
			if _, err := tx.Exec(ctx, "update sales.lottery_registrations set won = true, won_qty = $2, code_hash = $3, code_expires_at = $4 where id = $1", x.id, g, codeHash(s.Code(x.id)), expires); err != nil {
				return err
			}
			added++
			last = x.pos
		}
		if last > 0 {
			if _, err := tx.Exec(ctx, "update sales.lottery_moments set next_position = $2 where id = $1", id, last); err != nil {
				return err
			}
		}
		codesC.Add(int64(added))
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	s.log().Info("lottery draw next", "organiser", org, "lottery", id, "winners", added, "tickets", given)
	l, err := s.get(ctx, org, id, "")
	return l, added, err
}

// End ends a lottery: its product is on normal sale again (codes no longer needed).
func (s *Service) End(ctx context.Context, org, id string) (*Lottery, error) {
	if err := s.OfOrganiser(ctx, org, id); err != nil {
		return nil, err
	}
	var ended bool
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "update sales.lottery_moments set state = 'ended', ended_at = now() where id = $1 and state <> 'ended'", id)
		ended = err == nil && tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		return nil, err
	}
	if ended {
		s.log().Info("lottery ended", "organiser", org, "lottery", id)
	}
	return s.get(ctx, org, id, "")
}

// Page is one page of the draw's published order.
type Page struct {
	Entries []Entry `json:"entries"`
	Page    int     `json:"page"`
	Pages   int     `json:"pages"`
	Total   int     `json:"total"`
}

// Published is a page (1-based, PageSize entries) of the draw's published order: the entries in
// rank order with their quantity, flag and rank, so anyone can recompute it from the seed and check
// the list against the sealed hash. Only after the draw; it never changes then.
func (s *Service) Published(ctx context.Context, id string, page int) (*Page, error) {
	org, err := s.organiserOf(ctx, id)
	if err != nil {
		return nil, err
	}
	if page < 1 {
		page = 1
	}
	out := &Page{Entries: []Entry{}, Page: page}
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		l, err := loadTx(ctx, tx, id, false)
		if err != nil {
			return err
		}
		if l.state == "open" {
			return problem(http.StatusConflict, CodeNotDrawn, "The lottery has not been drawn yet.")
		}
		out.Total = l.l.Registrations
		out.Pages = max(1, (out.Total+PageSize-1)/PageSize)
		if page > out.Pages {
			return problem(http.StatusNotFound, CodeNotFound, "No such page.").With("pages", out.Pages)
		}
		rows, err := tx.Query(ctx, `select entry_ref, qty, flagged, rank_hex from sales.lottery_registrations where lottery_id = $1 and position > $2 and position <= $3
			order by position`, id, (page-1)*PageSize, page*PageSize)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Entry
			if err := rows.Scan(&e.ID, &e.Qty, &e.Flagged, &e.Rank); err != nil {
				return err
			}
			out.Entries = append(out.Entries, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// HeldBy is the open or drawn lottery holding a product on a day ("" when none): one for the
// whole product (no day) holds every day.
func (s *Service) HeldBy(ctx context.Context, org, eventID, productID, instance string) (string, error) {
	var id string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select id::text from sales.lottery_moments where event_id = $1 and product_id = $2 and state <> 'ended'
			and (instance_id is null or instance_id = $3) order by created_at limit 1`, eventID, productID, instance).Scan(&id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// HeldProducts names the open or drawn lottery holding each product of an event (availability:
// the shop links the product to its lottery).
func (s *Service) HeldProducts(ctx context.Context, org, eventID string) (map[string]string, error) {
	out := map[string]string{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select product_id::text, id::text from sales.lottery_moments where event_id = $1 and state <> 'ended' order by created_at", eventID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p, id string
			if err := rows.Scan(&p, &id); err != nil {
				return err
			}
			if _, ok := out[p]; !ok {
				out[p] = id
			}
		}
		return rows.Err()
	})
	return out, err
}
