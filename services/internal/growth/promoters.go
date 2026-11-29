package growth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
)

// Promoters lists an event's promoters with their codes, links and figures. Figures count real
// paid, non-refunded sales; a refund takes its order out, so commission follows refunds. Commission
// is the rate times the attributed net (rounded down) and owed is commission minus what was marked
// paid (negative when a refund came after the payout: to recover).
func (s *Service) Promoters(ctx context.Context, org, eventID string) ([]Promoter, []Code, error) {
	out := []Promoter{}
	codes := []Code{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		out, codes, err = promotersTx(ctx, tx, eventID, "")
		return err
	})
	return out, codes, err
}

func promotersTx(ctx context.Context, tx pgx.Tx, eventID, only string) ([]Promoter, []Code, error) {
	out := []Promoter{}
	idx := map[string]int{}
	var onlyArg *string
	if only != "" {
		onlyArg = &only
	}
	rows, err := tx.Query(ctx, `select p.id::text, p.event_id::text, p.name, p.kind, p.commission_bps, p.created_at,
			exists (select 1 from sales.promoter_stats_links l where l.promoter_id = p.id and l.revoked_at is null),
			coalesce((select sum(amount_minor) from sales.promoter_payout_marks m where m.promoter_id = p.id), 0)::bigint
		from sales.promoters p where p.event_id = $1 and ($2::uuid is null or p.id = $2) order by p.created_at, p.id`, eventID, onlyArg)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		p := Promoter{Codes: []Code{}, Links: []Link{}}
		if err := rows.Scan(&p.ID, &p.EventID, &p.Name, &p.Kind, &p.CommissionBps, &p.CreatedAt, &p.StatsLink, &p.MarkedPaidMinor); err != nil {
			rows.Close()
			return nil, nil, err
		}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// Figures per promoter: whole orders of kind sale.
	fr, err := tx.Query(ctx, `select promoter_id::text, simulated, coalesce(sum(orders), 0)::bigint, coalesce(sum(tickets), 0)::bigint, coalesce(sum(net_minor), 0)::bigint
		from sales.rollup_hourly where event_id = $1 and kind = 'sale' and product_id is null and promoter_id is not null group by 1, 2`, eventID)
	if err != nil {
		return nil, nil, err
	}
	for fr.Next() {
		var id string
		var sim bool
		var o, t, n int64
		if err := fr.Scan(&id, &sim, &o, &t, &n); err != nil {
			fr.Close()
			return nil, nil, err
		}
		i, ok := idx[id]
		if !ok {
			continue
		}
		if sim {
			out[i].SimulatedOrders, out[i].SimulatedTickets, out[i].SimulatedNet = o, t, n
		} else {
			out[i].Orders, out[i].Tickets, out[i].NetMinor = o, t, n
		}
	}
	fr.Close()
	if err := fr.Err(); err != nil {
		return nil, nil, err
	}
	for i := range out {
		out[i].CommissionMinor = out[i].NetMinor * int64(out[i].CommissionBps) / 10000
		out[i].OwedMinor = out[i].CommissionMinor - out[i].MarkedPaidMinor
	}
	cr, err := tx.Query(ctx, `select c.id::text, c.code, c.kind, c.promoter_id::text, c.percent_bps, c.amount_minor, c.product_ids::text[], c.shop, c.unlock_product_ids::text[],
			c.max_uses, c.starts_at, c.ends_at, c.disabled_at is not null,
			(select count(*) from sales.orders o where o.code_id = c.id and o.state = any($2))::int
		from sales.promo_codes c where c.event_id = $1 and ($3::uuid is null or c.promoter_id = $3) order by c.created_at, c.id`, eventID, useStates, onlyArg)
	if err != nil {
		return nil, nil, err
	}
	codes := []Code{}
	for cr.Next() {
		var c Code
		if err := cr.Scan(&c.ID, &c.Code, &c.Kind, &c.PromoterID, &c.PercentBps, &c.AmountMinor, &c.ProductIDs, &c.Shop, &c.UnlockProducts, &c.MaxUses, &c.StartsAt, &c.EndsAt, &c.Disabled, &c.Uses); err != nil {
			cr.Close()
			return nil, nil, err
		}
		if c.PromoterID != nil {
			if i, ok := idx[*c.PromoterID]; ok {
				out[i].Codes = append(out[i].Codes, c)
			}
		}
		codes = append(codes, c)
	}
	cr.Close()
	if err := cr.Err(); err != nil {
		return nil, nil, err
	}
	lr, err := tx.Query(ctx, `select id::text, promoter_id::text, slug, shop from sales.promo_links where event_id = $1 and ($2::uuid is null or promoter_id = $2) order by created_at, id`, eventID, onlyArg)
	if err != nil {
		return nil, nil, err
	}
	defer lr.Close()
	for lr.Next() {
		var l Link
		if err := lr.Scan(&l.ID, &l.PromoterID, &l.Slug, &l.Shop); err != nil {
			return nil, nil, err
		}
		if i, ok := idx[l.PromoterID]; ok {
			out[i].Links = append(out[i].Links, l)
		}
	}
	return out, codes, lr.Err()
}

// MarkPaid records that the organiser paid a promoter's owed commission outside EPS (a record
// only: no money moves). The amount is what is owed now.
func (s *Service) MarkPaid(ctx context.Context, org, eventID, promoterID, currency, by string) (int64, error) {
	var amount int64
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		// The promoter row locked: two clicks record one payout.
		var ev string
		if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1 for update`, promoterID).Scan(&ev); err != nil || ev != eventID {
			return notFound()
		}
		ps, _, err := promotersTx(ctx, tx, eventID, promoterID)
		if err != nil {
			return err
		}
		if len(ps) != 1 || ps[0].OwedMinor <= 0 {
			return apperr.New(http.StatusConflict, "conflict", "Nothing is owed to this promoter.", false)
		}
		amount = ps[0].OwedMinor
		_, err = tx.Exec(ctx, `insert into sales.promoter_payout_marks (organiser_id, promoter_id, currency, amount_minor, marked_by) values ($1, $2, $3, $4, $5)`,
			org, promoterID, currency, amount, by)
		return err
	})
	return amount, err
}

func tokenHash(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

var statsTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

// StatsLink makes a new read-only stats link for a promoter (any earlier one is revoked); the token
// is in the answer once, only its SHA-256 is stored.
func (s *Service) StatsLink(ctx context.Context, org, eventID, promoterID string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ev string
		if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1 for update`, promoterID).Scan(&ev); err != nil || ev != eventID {
			return notFound()
		}
		if _, err := tx.Exec(ctx, `update sales.promoter_stats_links set revoked_at = now() where promoter_id = $1 and revoked_at is null`, promoterID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into sales.promoter_stats_links (organiser_id, promoter_id, token_hash) values ($1, $2, $3)`, org, promoterID, tokenHash(tok))
		return err
	})
	return tok, err
}

// RevokeStatsLink ends a promoter's stats link: opening it then shows nothing.
func (s *Service) RevokeStatsLink(ctx context.Context, org, eventID, promoterID string) error {
	return db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ev string
		if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1`, promoterID).Scan(&ev); err != nil || ev != eventID {
			return notFound()
		}
		_, err := tx.Exec(ctx, `update sales.promoter_stats_links set revoked_at = now() where promoter_id = $1 and revoked_at is null`, promoterID)
		return err
	})
}

// PromoterStats is what a stats link shows: one promoter's own codes, links and real sales, and
// nothing of other promoters or buyers.
type PromoterStats struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	EventID  string `json:"eventId"`
	Orders   int64  `json:"orders"`
	Tickets  int64  `json:"tickets"`
	NetMinor int64  `json:"netMinor"`
	Codes    []struct {
		Code string `json:"code"`
		Uses int    `json:"uses"`
	} `json:"codes"`
	Links         []string `json:"links"`
	CommissionBps int      `json:"commissionBps"`
	OwedMinor     int64    `json:"owedMinor"`
	Currency      string   `json:"currency"`
	// OrganiserID is for the page's links (never shown).
	OrganiserID string `json:"organiserId"`
}

// ErrLinkRevoked is a stats link that is unknown or revoked.
var ErrLinkRevoked = errors.New("growth: stats link not valid")

// StatsByLink reads one promoter's figures by their link token.
func (s *Service) StatsByLink(ctx context.Context, tok string) (*PromoterStats, error) {
	if !statsTokenPattern.MatchString(tok) {
		return nil, ErrLinkRevoked
	}
	var org, promoter string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select organiser_id::text, promoter_id::text from sales.promoter_stats_link($1)`, tokenHash(tok)).Scan(&org, &promoter)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLinkRevoked
	}
	if err != nil {
		return nil, err
	}
	var out *PromoterStats
	err = db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var ev string
		if err := tx.QueryRow(ctx, `select event_id::text from sales.promoters where id = $1`, promoter).Scan(&ev); err != nil {
			return err
		}
		ps, _, err := promotersTx(ctx, tx, ev, promoter)
		if err != nil {
			return err
		}
		if len(ps) != 1 {
			return ErrLinkRevoked
		}
		p := ps[0]
		out = &PromoterStats{Name: p.Name, Kind: p.Kind, EventID: p.EventID, Orders: p.Orders, Tickets: p.Tickets, NetMinor: p.NetMinor, CommissionBps: p.CommissionBps, OwedMinor: p.OwedMinor, OrganiserID: org, Links: []string{}}
		for _, c := range p.Codes {
			out.Codes = append(out.Codes, struct {
				Code string `json:"code"`
				Uses int    `json:"uses"`
			}{c.Code, c.Uses})
		}
		for _, l := range p.Links {
			out.Links = append(out.Links, l.Slug)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if cur, err := s.EventCurrency(ctx, org, out.EventID); err == nil {
		out.Currency = cur
	} else {
		out.Currency = "RON"
	}
	return out, nil
}
