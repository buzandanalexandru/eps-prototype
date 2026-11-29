// Package growth is step 10's organiser growth on the sales side (G1, C6, G3, B11): promo,
// influencer and access codes, tracked links and attribution at hold time (checkout.Promo),
// promoters with their stats links and commission, the sales roll-up and summary, the payouts list
// and the audience. Every read and write runs under the organiser's scope (row-level security);
// ids of another organiser resolve as not found.
package growth

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
)

// Service is the growth side of the core and worker.
type Service struct {
	Pool *pgxpool.Pool
	Now  func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

var (
	codePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{4,31}$`)
	refPattern  = regexp.MustCompile(`^[a-z0-9]{8,24}$`)
	shopPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

	codesRefused = metrics.NewCounter("eps_promo_codes_refused_total", "Codes refused at a check or a hold (unknown, used up or out of window).")
	codesClaimed = metrics.NewCounter("eps_promo_codes_claimed_total", "Holds that took a code's use.")
)

// NormaliseCode is a code as stored: trimmed, upper case. Codes are case-insensitive.
func NormaliseCode(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }

// LiveStates are the order states that use a code: held, paying, failed and retrying, paid and
// issued. An order that expires or is cancelled unpaid gives its use back.
var useStates = []string{checkout.Held, checkout.Paying, checkout.PaymentFailed, checkout.Paid, checkout.Issued}

func refused(status int, code, msg string) *apperr.Problem {
	codesRefused.Inc()
	return apperr.New(status, code, msg, false)
}

// ErrCodeInvalid and friends are the answers for a code that cannot be used.
func codeInvalid() *apperr.Problem {
	return refused(http.StatusUnprocessableEntity, apperr.CodeInvalid, "This code is not valid for this event.")
}

type codeRow struct {
	id, code, kind  string
	promoter        *string
	percent         *int
	amount          *int64
	products        []string
	shop            *string
	unlock          []string
	maxUses         *int
	startsAt, endAt *time.Time
	disabled        *time.Time
}

const codeCols = `id::text, code, kind, promoter_id::text, percent_bps, amount_minor, product_ids::text[], shop, unlock_product_ids::text[], max_uses, starts_at, ends_at, disabled_at`

func scanCode(r pgx.Row) (*codeRow, error) {
	var c codeRow
	err := r.Scan(&c.id, &c.code, &c.kind, &c.promoter, &c.percent, &c.amount, &c.products, &c.shop, &c.unlock, &c.maxUses, &c.startsAt, &c.endAt, &c.disabled)
	return &c, err
}

func usesTx(ctx context.Context, tx pgx.Tx, codeID string) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `select count(*) from sales.orders where code_id = $1 and state = any($2)`, codeID, useStates).Scan(&n)
	return n, err
}

// Resolve is checkout.Promo's read-only check of a typed code and a tracked link's ref.
func (s *Service) Resolve(ctx context.Context, org, eventID, code, ref string, now time.Time) (*checkout.Promotion, error) {
	code = NormaliseCode(code)
	ref = strings.TrimSpace(strings.ToLower(ref))
	if code == "" && ref == "" {
		return nil, nil
	}
	p := &checkout.Promotion{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if code != "" {
			if !codePattern.MatchString(code) {
				return codeInvalid()
			}
			c, err := scanCode(tx.QueryRow(ctx, `select `+codeCols+` from sales.promo_codes where event_id = $1 and code = $2`, eventID, code))
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.disabled != nil) {
				return codeInvalid()
			}
			if err != nil {
				return err
			}
			if (c.startsAt != nil && now.Before(*c.startsAt)) || (c.endAt != nil && !now.Before(*c.endAt)) {
				return refused(http.StatusUnprocessableEntity, apperr.CodeExpired, "This code is not valid at this time.")
			}
			if c.maxUses != nil {
				n, err := usesTx(ctx, tx, c.id)
				if err != nil {
					return err
				}
				if n >= *c.maxUses {
					return refused(http.StatusConflict, apperr.CodeUsedUp, "This code has been used up.")
				}
			}
			p.CodeID, p.Code, p.Kind, p.ProductIDs, p.UnlockProducts, p.MaxUses = c.id, c.code, c.kind, c.products, c.unlock, c.maxUses
			if c.percent != nil {
				p.PercentBps = *c.percent
			}
			if c.amount != nil {
				p.AmountMinor = *c.amount
			}
			if c.shop != nil {
				p.Shop = *c.shop
			}
			if c.promoter != nil {
				p.PromoterID, p.Source = *c.promoter, "code"
			}
		}
		// A link counts only when no promoter's code decided the attribution (a typed code wins;
		// a plain promo code keeps the link's promoter). A ref that does not resolve is ignored.
		if p.Source == "" && ref != "" && refPattern.MatchString(ref) {
			var linkID, promoter string
			err := tx.QueryRow(ctx, `select id::text, promoter_id::text from sales.promo_links where event_id = $1 and slug = $2`, eventID, ref).Scan(&linkID, &promoter)
			if err == nil {
				p.LinkID, p.PromoterID, p.Source = linkID, promoter, "link"
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ClaimTx is checkout.Promo's usage-limit check, before the order row is inserted: the code row is
// locked first (so the order's foreign key share lock on it never deadlocks with another hold's
// update lock), then the uses of live and paid orders are counted; the lock is held until the
// order commits, so of concurrent holds exactly the limit get the code.
func (s *Service) ClaimTx(ctx context.Context, tx pgx.Tx, p *checkout.Promotion, orderID string) error {
	var max *int
	var disabled *time.Time
	err := tx.QueryRow(ctx, `select max_uses, disabled_at from sales.promo_codes where id = $1 for update`, p.CodeID).Scan(&max, &disabled)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && disabled != nil) {
		return codeInvalid()
	}
	if err != nil {
		return err
	}
	if max != nil {
		n, err := usesTx(ctx, tx, p.CodeID)
		if err != nil {
			return err
		}
		if n >= *max {
			return refused(http.StatusConflict, apperr.CodeUsedUp, "This code has been used up.")
		}
	}
	codesClaimed.Inc()
	return nil
}

var _ checkout.Promo = (*Service)(nil)

// --- Studio: promoters, codes and links ------------------------------------------------------

// Promoter is a promoter, influencer or partner of an event with their codes, links and figures.
type Promoter struct {
	ID            string `json:"id"`
	EventID       string `json:"eventId"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	CommissionBps int    `json:"commissionBps"`
	Codes         []Code `json:"codes"`
	Links         []Link `json:"links"`
	// Figures from the roll-up: real paid, non-refunded sales (Simulated* from rehearsals).
	Orders           int64     `json:"orders"`
	Tickets          int64     `json:"tickets"`
	NetMinor         int64     `json:"netMinor"`
	SimulatedOrders  int64     `json:"simulatedOrders"`
	SimulatedTickets int64     `json:"simulatedTickets"`
	SimulatedNet     int64     `json:"simulatedNetMinor"`
	CommissionMinor  int64     `json:"commissionMinor"`
	MarkedPaidMinor  int64     `json:"markedPaidMinor"`
	OwedMinor        int64     `json:"owedMinor"`
	StatsLink        bool      `json:"statsLink"`
	CreatedAt        time.Time `json:"createdAt"`
}

// Code is a promo, influencer or access code.
type Code struct {
	ID             string     `json:"id"`
	Code           string     `json:"code"`
	Kind           string     `json:"kind"`
	PromoterID     *string    `json:"promoterId,omitempty"`
	PercentBps     *int       `json:"percentBps,omitempty"`
	AmountMinor    *int64     `json:"amountMinor,omitempty"`
	ProductIDs     []string   `json:"productIds"`
	Shop           *string    `json:"shop,omitempty"`
	UnlockProducts []string   `json:"unlockProductIds"`
	MaxUses        *int       `json:"maxUses,omitempty"`
	Uses           int        `json:"uses"`
	StartsAt       *time.Time `json:"startsAt,omitempty"`
	EndsAt         *time.Time `json:"endsAt,omitempty"`
	Disabled       bool       `json:"disabled"`
}

// Link is a tracked link.
type Link struct {
	ID         string  `json:"id"`
	PromoterID string  `json:"promoterId"`
	Slug       string  `json:"slug"`
	Shop       *string `json:"shop,omitempty"`
}

func invalid(field, msg string) *apperr.Problem {
	return apperr.New(http.StatusUnprocessableEntity, "invalid_request", msg, false).With("field", field)
}

func notFound() *apperr.Problem {
	return apperr.New(http.StatusNotFound, "not_found", "Not found.", false)
}

// NewPromoter is a promoter to create.
type NewPromoter struct {
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	CommissionBps int    `json:"commissionBps"`
}

// CreatePromoter adds a promoter to an event of the organiser.
func (s *Service) CreatePromoter(ctx context.Context, org, eventID string, in NewPromoter) (string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		return "", invalid("name", "A name of 1 to 80 characters is required.")
	}
	if in.Kind != "influencer" && in.Kind != "promoter" && in.Kind != "partner" {
		return "", invalid("kind", "The kind is influencer, promoter or partner.")
	}
	if in.CommissionBps < 0 || in.CommissionBps > 5000 {
		return "", invalid("commissionBps", "Commission is 0% to 50%.")
	}
	id := uuid.NewString()
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `insert into sales.promoters (id, organiser_id, event_id, name, kind, commission_bps) values ($1, $2, $3, $4, $5, $6)`,
			id, org, eventID, name, in.Kind, in.CommissionBps)
		return err
	})
	return id, err
}

// NewCode is a code to create.
type NewCode struct {
	Code           string     `json:"code"`
	Kind           string     `json:"kind"`
	PromoterID     *string    `json:"promoterId,omitempty"`
	PercentBps     *int       `json:"percentBps,omitempty"`
	AmountMinor    *int64     `json:"amountMinor,omitempty"`
	ProductIDs     []string   `json:"productIds,omitempty"`
	Shop           *string    `json:"shop,omitempty"`
	UnlockProducts []string   `json:"unlockProductIds,omitempty"`
	MaxUses        *int       `json:"maxUses,omitempty"`
	StartsAt       *time.Time `json:"startsAt,omitempty"`
	EndsAt         *time.Time `json:"endsAt,omitempty"`
}

func uuids(field string, ids []string) ([]string, error) {
	out := []string{}
	if len(ids) > 50 {
		return nil, invalid(field, "At most 50 products.")
	}
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return nil, invalid(field, "Product ids are uuids.")
		}
		out = append(out, id)
	}
	return out, nil
}

// CreateCode adds a promo, influencer (a promoter's discount) or access code to an event. Codes are
// at least 5 characters (letters, digits, - and _), case-insensitive and unique per event.
func (s *Service) CreateCode(ctx context.Context, org, eventID string, in NewCode) (string, error) {
	code := NormaliseCode(in.Code)
	if !codePattern.MatchString(code) {
		return "", invalid("code", "A code has 5 to 32 letters, digits, - or _.")
	}
	switch in.Kind {
	case "discount":
		if (in.PercentBps == nil) == (in.AmountMinor == nil) {
			return "", invalid("percentBps", "A discount is a percentage or an amount.")
		}
		if in.PercentBps != nil && (*in.PercentBps < 1 || *in.PercentBps > 10000) {
			return "", invalid("percentBps", "A percentage is 0.01% to 100%.")
		}
		if in.AmountMinor != nil && *in.AmountMinor < 1 {
			return "", invalid("amountMinor", "An amount is at least 0.01.")
		}
		if in.Shop != nil || len(in.UnlockProducts) > 0 {
			return "", invalid("kind", "Only access codes open a shop or unlock products.")
		}
	case "access":
		if in.PercentBps != nil || in.AmountMinor != nil {
			return "", invalid("kind", "An access code gives no discount.")
		}
		if (in.Shop == nil || *in.Shop == "") && len(in.UnlockProducts) == 0 {
			return "", invalid("shop", "An access code opens a shop or unlocks products.")
		}
	default:
		return "", invalid("kind", "The kind is discount or access.")
	}
	if in.Shop != nil && !shopPattern.MatchString(*in.Shop) {
		return "", invalid("shop", "Unknown shop.")
	}
	if in.MaxUses != nil && (*in.MaxUses < 1 || *in.MaxUses > 1000000) {
		return "", invalid("maxUses", "A usage limit is 1 to 1,000,000.")
	}
	if in.StartsAt != nil && in.EndsAt != nil && !in.StartsAt.Before(*in.EndsAt) {
		return "", invalid("endsAt", "The window ends after it starts.")
	}
	products, err := uuids("productIds", in.ProductIDs)
	if err != nil {
		return "", err
	}
	unlock, err := uuids("unlockProductIds", in.UnlockProducts)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if in.PromoterID != nil {
			var ev string
			if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1`, *in.PromoterID).Scan(&ev); err != nil || ev != eventID {
				return invalid("promoterId", "Unknown promoter.")
			}
		}
		_, err := tx.Exec(ctx, `insert into sales.promo_codes (id, organiser_id, event_id, code, kind, promoter_id, percent_bps, amount_minor, product_ids, shop, unlock_product_ids, max_uses, starts_at, ends_at)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9::uuid[], $10, $11::uuid[], $12, $13, $14)`,
			id, org, eventID, code, in.Kind, in.PromoterID, in.PercentBps, in.AmountMinor, products, in.Shop, unlock, in.MaxUses, in.StartsAt, in.EndsAt)
		if isUnique(err) {
			return apperr.New(http.StatusConflict, "conflict", "This code already exists for this event.", false).With("field", "code")
		}
		return err
	})
	return id, err
}

// DisableCode stops a code (holds already made with it keep their price).
func (s *Service) DisableCode(ctx context.Context, org, eventID, codeID string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update sales.promo_codes set disabled_at = coalesce(disabled_at, now()) where id = $1 and event_id = $2`, codeID, eventID)
		if err == nil && tag.RowsAffected() == 0 {
			return notFound()
		}
		return err
	})
}

const slugAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomSlug(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = slugAlphabet[int(b[i])%len(slugAlphabet)]
	}
	return string(b)
}

// CreateLink adds a tracked link for a promoter, optionally to one shop of the event.
func (s *Service) CreateLink(ctx context.Context, org, eventID, promoterID string, shop *string) (*Link, error) {
	if shop != nil && (*shop == "" || !shopPattern.MatchString(*shop)) {
		return nil, invalid("shop", "Unknown shop.")
	}
	l := &Link{ID: uuid.NewString(), PromoterID: promoterID, Slug: randomSlug(10), Shop: shop}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ev string
		if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1`, promoterID).Scan(&ev); err != nil || ev != eventID {
			return notFound()
		}
		_, err := tx.Exec(ctx, `insert into sales.promo_links (id, organiser_id, event_id, promoter_id, slug, shop) values ($1, $2, $3, $4, $5, $6)`,
			l.ID, org, eventID, promoterID, l.Slug, shop)
		return err
	})
	if err != nil {
		return nil, err
	}
	return l, nil
}
