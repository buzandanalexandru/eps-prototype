package growth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
)

// Buyer is one person who paid for the organiser's orders (audience spec), keyed by the email
// they gave. Only the organiser's own orders count; erased people and rehearsal orders never
// appear.
type Buyer struct {
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	Account     bool      `json:"account"`
	Orders      int64     `json:"orders"`
	SpentRON    int64     `json:"spentRonMinor"`
	SpentEUR    int64     `json:"spentEurMinor"`
	LastOrderAt time.Time `json:"lastOrderAt"`
	// Marketing consent as last recorded at checkout: given or not, when, and the wording shown.
	Marketing   bool            `json:"marketing"`
	ConsentAt   *time.Time      `json:"consentAt,omitempty"`
	ConsentText json.RawMessage `json:"consentText,omitempty"`
}

// AudiencePage is a page of buyers in email order; Next is the cursor of the next page ("" at the
// end).
type AudiencePage struct {
	Buyers []Buyer `json:"buyers"`
	Next   string  `json:"next"`
}

// Audience scopes.
const (
	ScopeConsenting = "consenting"
	ScopeAll        = "all"
)

var audienceExports = metrics.NewCounter("eps_audience_exports_total", "Audience export pages served (each audited).")

// Audience reads a page of buyers (at most 1,000 for the screen, 2,000 per export page). scope
// "consenting" keeps buyers whose last recorded marketing consent was given.
func (s *Service) Audience(ctx context.Context, org, scope, after string, limit int) (*AudiencePage, error) {
	if limit <= 0 || limit > 2000 {
		limit = 100
	}
	if scope != ScopeAll {
		scope = ScopeConsenting
	}
	out := &AudiencePage{Buyers: []Buyer{}}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		out, err = audienceTx(ctx, tx, scope, after, limit)
		return err
	})
	return out, err
}

func audienceTx(ctx context.Context, tx pgx.Tx, scope, after string, limit int) (*AudiencePage, error) {
	out := &AudiencePage{Buyers: []Buyer{}}
	// Keyset over the distinct emails first (an index range on orders_audience_idx), then only
	// those buyers are aggregated (step 10 review).
	var emails []string
	er, err := tx.Query(ctx, `select distinct buyer_email from sales.orders
		where buyer_email is not null and state in ('paid', 'issued') and buyer_email > $1 and not rehearsal and buyer_id not like 'erased:%'
		order by buyer_email limit $2`, after, limit+1)
	if err != nil {
		return nil, err
	}
	for er.Next() {
		var e string
		if err := er.Scan(&e); err != nil {
			er.Close()
			return nil, err
		}
		emails = append(emails, e)
	}
	er.Close()
	if err := er.Err(); err != nil {
		return nil, err
	}
	more := len(emails) > limit
	if more {
		emails = emails[:limit]
	}
	if len(emails) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `with b as (
			select o.buyer_email as email, count(*)::bigint as orders,
				coalesce(sum(o.total_minor) filter (where o.currency = 'RON'), 0)::bigint as ron,
				coalesce(sum(o.total_minor) filter (where o.currency = 'EUR'), 0)::bigint as eur,
				max(coalesce(o.paid_at, o.created_at)) as last_at,
				(array_agg(o.buyer_name order by coalesce(o.paid_at, o.created_at) desc) filter (where o.buyer_name is not null))[1] as name,
				bool_or(o.buyer_kind = 'account') as account
			from sales.orders o
			where o.buyer_email = any($1) and o.state in ('paid', 'issued') and not o.rehearsal and o.buyer_id not like 'erased:%'
			group by o.buyer_email
		)
		select b.email, coalesce(b.name, ''), b.account, b.orders, b.ron, b.eur, b.last_at, coalesce(c.granted, false), c.recorded_at, c.wording
		from b left join lateral (
			select oc.granted, oc.recorded_at, oc.wording from sales.order_consents oc
			join sales.orders o2 on o2.organiser_id = oc.organiser_id and o2.id = oc.order_id
			where o2.buyer_email = b.email and o2.state in ('paid', 'issued') and not o2.rehearsal and oc.purpose = 'marketing'
			order by oc.recorded_at desc limit 1) c on true
		where $2 = 'all' or coalesce(c.granted, false)
		order by b.email`, emails, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b Buyer
		var wording []byte
		if err := rows.Scan(&b.Email, &b.Name, &b.Account, &b.Orders, &b.SpentRON, &b.SpentEUR, &b.LastOrderAt, &b.Marketing, &b.ConsentAt, &wording); err != nil {
			return nil, err
		}
		if len(wording) > 0 {
			b.ConsentText = wording
		}
		out.Buyers = append(out.Buyers, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if more {
		out.Next = emails[len(emails)-1]
	}
	return out, nil
}

// ExportPage is one audited export page (2,000 buyers at most, so every answer stays far under the
// web host's response limit). Only owners export every buyer; admins export consenting buyers.
func (s *Service) ExportPage(ctx context.Context, org, actor, role, scope, after string, page int) (*AudiencePage, error) {
	if scope != ScopeAll {
		scope = ScopeConsenting
	}
	if scope == ScopeAll && role != "owner" {
		return nil, apperr.New(http.StatusForbidden, "forbidden", "Only the owner exports every buyer.", false)
	}
	if page < 1 || page > 10000 {
		page = 1
	}
	var out *AudiencePage
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		var err error
		if out, err = audienceTx(ctx, tx, scope, after, 2000); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into sales.audience_exports (organiser_id, actor, role, scope, kind, cursor, rows) values ($1, $2, $3, $4, 'export', $5, $6)`,
			org, actor, role, scope, after, len(out.Buyers))
		return err
	})
	if err == nil {
		audienceExports.Inc()
		if s.Log != nil {
			s.Log.Info("audience export part", "organiser", org, "actor", actor, "role", role, "scope", scope, "rows", len(out.Buyers), "part", page)
		}
	}
	return out, err
}

// Export is an audit row.
type Export struct {
	Actor string    `json:"actor"`
	Role  string    `json:"role"`
	Scope string    `json:"scope"`
	Kind  string    `json:"kind"`
	First bool      `json:"first"` // the export's first part (no cursor)
	Rows  int       `json:"rows"`
	At    time.Time `json:"at"`
}

// Exports are the organiser's last 20 audited export pages.
func (s *Service) Exports(ctx context.Context, org string) ([]Export, error) {
	out := []Export{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select actor, role, scope, kind, cursor = '', rows, at from sales.audience_exports order by at desc limit 20`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Export
			if err := rows.Scan(&e.Actor, &e.Role, &e.Scope, &e.Kind, &e.First, &e.Rows, &e.At); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

// WithdrawMarketing records every marketing consent of a person's orders (their account, and guest
// orders with their verified email) as withdrawn now, at every organiser; it returns how many
// organisers had one.
func (s *Service) WithdrawMarketing(ctx context.Context, sub, email string) (int, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var orgs []string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select organiser_id::text from sales.person_organisers($1, $2)`, sub, email)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o string
			if err := rows.Scan(&o); err != nil {
				return err
			}
			orgs = append(orgs, o)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, org := range orgs {
		var changed int64
		if err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `update sales.order_consents c set granted = false, recorded_at = now()
				from sales.orders o where o.organiser_id = c.organiser_id and o.id = c.order_id and c.purpose = 'marketing' and c.granted
				and (o.buyer_id = $1 or ($2 <> '' and o.buyer_kind = 'guest' and o.buyer_email = $2))`, sub, email)
			changed = tag.RowsAffected()
			return err
		}); err != nil {
			return n, err
		}
		if changed > 0 {
			n++
		}
	}
	return n, nil
}
