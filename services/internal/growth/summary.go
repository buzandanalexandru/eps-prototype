package growth

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
)

// Figures are orders, tickets and money (minor units, one currency).
type Figures struct {
	Orders        int64 `json:"orders"`
	Tickets       int64 `json:"tickets"`
	GrossMinor    int64 `json:"grossMinor"`
	FeeMinor      int64 `json:"feeMinor"`
	NetMinor      int64 `json:"netMinor"`
	DiscountMinor int64 `json:"discountMinor"`
}

func (f *Figures) add(o Figures) {
	f.Orders += o.Orders
	f.Tickets += o.Tickets
	f.GrossMinor += o.GrossMinor
	f.FeeMinor += o.FeeMinor
	f.NetMinor += o.NetMinor
	f.DiscountMinor += o.DiscountMinor
}

// Row is one line of a breakdown.
type Row struct {
	Key string `json:"key"`
	Figures
}

// PromoterRow is one promoter on the leaderboard.
type PromoterRow struct {
	PromoterID string `json:"promoterId"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Figures
}

// Summary is an event's sales figures (organiser-dashboard spec). Sales holds new-ticket sales
// (kind sale); every breakdown (by product, day, shop) sums to it. Upgrades and resale are their
// own lines: they sell no new tickets.
type Summary struct {
	EventID           string        `json:"eventId"`
	Currency          string        `json:"currency"`
	IncludesSimulated bool          `json:"includesSimulated"`
	Sales             Figures       `json:"sales"`
	Upgrades          Figures       `json:"upgrades"`
	Resale            Figures       `json:"resale"`
	Simulated         Figures       `json:"simulated"`
	ByProduct         []Row         `json:"byProduct"`
	ByDay             []Row         `json:"byDay"`
	ByShop            []Row         `json:"byShop"`
	Promoters         []PromoterRow `json:"promoters"`
	// States counts the event's own orders (not rehearsals) by state: held, paying, payment failed
	// (declined), expired, cancelled and refunded are never revenue.
	States    map[string]int64 `json:"states"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

// Timezone of the day buckets (design D3): the organisers' time zone.
const Timezone = "Europe/Bucharest"

// Summary reads an event's figures from the roll-up (and its order states from the orders); an
// event without figures is an empty summary in its currency.
func (s *Service) Summary(ctx context.Context, org, eventID, currency string, simulated bool) (*Summary, error) {
	return s.SummaryView(ctx, org, eventID, currency, simulated, false)
}

type stateCache struct {
	at     time.Time
	counts map[string]int64
}

// SummaryView is Summary; leaderboard only reads totals and promoters (the leaderboard's poll).
func (s *Service) SummaryView(ctx context.Context, org, eventID, currency string, simulated, leaderboard bool) (*Summary, error) {
	out := &Summary{EventID: eventID, Currency: currency, IncludesSimulated: simulated, ByProduct: []Row{}, ByDay: []Row{}, ByShop: []Row{}, Promoters: []PromoterRow{},
		States: map[string]int64{}, UpdatedAt: s.now().UTC()}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		scan := func(q string, args []any, each func(key string, f Figures)) error {
			rows, err := tx.Query(ctx, q, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var k string
				var f Figures
				if err := rows.Scan(&k, &f.Orders, &f.Tickets, &f.GrossMinor, &f.FeeMinor, &f.NetMinor, &f.DiscountMinor); err != nil {
					return err
				}
				each(k, f)
			}
			return rows.Err()
		}
		sums := `coalesce(sum(orders), 0)::bigint, coalesce(sum(tickets), 0)::bigint, coalesce(sum(gross_minor), 0)::bigint, coalesce(sum(fee_minor), 0)::bigint,
			coalesce(sum(net_minor), 0)::bigint, coalesce(sum(discount_minor), 0)::bigint`
		where := `from sales.rollup_hourly where event_id = $1 and currency = $2 and (not simulated or $3)`
		args := []any{eventID, currency, simulated}
		if err := scan(`select kind || ':' || simulated::text, `+sums+` `+where+` and product_id is null group by kind, simulated`, args, func(k string, f Figures) {
			switch k {
			case "sale:false", "sale:true":
				out.Sales.add(f)
			case "upgrade:false", "upgrade:true":
				out.Upgrades.add(f)
			case "resale:false", "resale:true":
				out.Resale.add(f)
			}
			if k == "sale:true" || k == "upgrade:true" || k == "resale:true" {
				out.Simulated.add(f)
			}
		}); err != nil {
			return err
		}
		if leaderboard {
			goto promoters
		}
		if err := scan(`select product_id::text, `+sums+` `+where+` and kind = 'sale' and product_id is not null group by product_id having sum(orders) <> 0 or sum(gross_minor) <> 0 order by product_id`, args, func(k string, f Figures) {
			out.ByProduct = append(out.ByProduct, Row{k, f})
		}); err != nil {
			return err
		}
		if err := scan(`select to_char((hour at time zone '`+Timezone+`')::date, 'YYYY-MM-DD'), `+sums+` `+where+` and kind = 'sale' and product_id is null group by 1 having sum(orders) <> 0 or sum(gross_minor) <> 0 order by 1`, args, func(k string, f Figures) {
			out.ByDay = append(out.ByDay, Row{k, f})
		}); err != nil {
			return err
		}
		if err := scan(`select channel, `+sums+` `+where+` and kind = 'sale' and product_id is null group by channel having sum(orders) <> 0 or sum(gross_minor) <> 0 order by channel`, args, func(k string, f Figures) {
			out.ByShop = append(out.ByShop, Row{k, f})
		}); err != nil {
			return err
		}
	promoters:
		rows, err := tx.Query(ctx, `select p.id::text, p.name, p.kind, `+sums+` from sales.promoters p
			left join sales.rollup_hourly r on r.organiser_id = p.organiser_id and r.promoter_id = p.id and r.event_id = $1 and r.currency = $2
				and (not r.simulated or $3) and r.kind = 'sale' and r.product_id is null
			where p.event_id = $1 group by p.id, p.name, p.kind order by 5 desc, 8 desc, p.name`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p PromoterRow
			if err := rows.Scan(&p.PromoterID, &p.Name, &p.Kind, &p.Orders, &p.Tickets, &p.GrossMinor, &p.FeeMinor, &p.NetMinor, &p.DiscountMinor); err != nil {
				rows.Close()
				return err
			}
			out.Promoters = append(out.Promoters, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if leaderboard {
			return nil
		}
		// Other states as counts: cached 10 s per event (step 10 review: not a count of every order
		// on every poll), with the event's rehearsals when simulated sales are included.
		key := org + "|" + eventID + "|" + strconv.FormatBool(simulated)
		if c, ok := s.states.Load(key); ok && time.Since(c.(stateCache).at) < 10*time.Second {
			out.States = c.(stateCache).counts
			return nil
		}
		st, err := tx.Query(ctx, `select state, count(*) from sales.orders where kind = 'sale' and (event_id = $1 or ($2 and event_id in
			(select event_id from sales.sales where rehearsal_of_event = $1))) group by state`, eventID, simulated)
		if err != nil {
			return err
		}
		defer st.Close()
		counts := map[string]int64{}
		for st.Next() {
			var k string
			var n int64
			if err := st.Scan(&k, &n); err != nil {
				return err
			}
			counts[k] = n
		}
		if err := st.Err(); err != nil {
			return err
		}
		out.States = counts
		s.states.Store(key, stateCache{at: time.Now(), counts: counts})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Payout is one simulated weekly payout (payouts spec): the organiser's net of the week (sales,
// upgrades and resale fees, rehearsals excluded), Monday to Sunday in Bucharest.
type Payout struct {
	WeekStart string `json:"weekStart"`
	WeekEnd   string `json:"weekEnd"`
	Currency  string `json:"currency"`
	NetMinor  int64  `json:"netMinor"`
	Orders    int64  `json:"orders"`
	// Status: scheduled (the current week, or the week just ended until its Wednesday) or
	// paid_simulated. No money moves.
	Status string `json:"status"`
	// Adjusts names the paid week a later change belongs to (step 10 review: a paid week is frozen;
	// a refund or late payment after it is its own scheduled line).
	Adjusts string `json:"adjusts,omitempty"`
}

// Payouts lists the last weeks with sales, newest first. A week once paid (simulated) is frozen at
// its paid amount; a later change to it (a refund, a late payment) is shown as an adjustment line
// scheduled with the current week.
func (s *Service) Payouts(ctx context.Context, org string) ([]Payout, error) {
	out := []Payout{}
	now := s.now()
	loc, _ := time.LoadLocation(Timezone)
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select to_char(date_trunc('week', hour at time zone '`+Timezone+`'), 'YYYY-MM-DD'), currency,
				coalesce(sum(net_minor), 0)::bigint, coalesce(sum(orders), 0)::bigint
			from sales.rollup_hourly where not simulated and product_id is null
			group by 1, 2 having sum(orders) <> 0 or sum(net_minor) <> 0 order by 1 desc, 2 limit 52`)
		if err != nil {
			return err
		}
		var live []Payout
		for rows.Next() {
			var p Payout
			if err := rows.Scan(&p.WeekStart, &p.Currency, &p.NetMinor, &p.Orders); err != nil {
				rows.Close()
				return err
			}
			live = append(live, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		curStart := now.In(loc)
		curStart = time.Date(curStart.Year(), curStart.Month(), curStart.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -((int(curStart.Weekday()) + 6) % 7))
		for _, p := range live {
			start, err := time.ParseInLocation("2006-01-02", p.WeekStart, loc)
			if err != nil {
				return err
			}
			p.WeekEnd = start.AddDate(0, 0, 6).Format("2006-01-02")
			// Paid (simulated) on the Wednesday after the week ends.
			if now.Before(start.AddDate(0, 0, 9)) {
				p.Status = "scheduled"
				out = append(out, p)
				continue
			}
			p.Status = "paid_simulated"
			var frozen, forders int64
			err = tx.QueryRow(ctx, `insert into sales.payout_weeks (organiser_id, week_start, currency, net_minor, orders) values ($1, $2, $3, $4, $5)
				on conflict (organiser_id, week_start, currency) do update set week_start = excluded.week_start returning net_minor, orders`,
				org, p.WeekStart, p.Currency, p.NetMinor, p.Orders).Scan(&frozen, &forders)
			if err != nil {
				return err
			}
			if frozen != p.NetMinor || forders != p.Orders {
				out = append(out, Payout{WeekStart: curStart.Format("2006-01-02"), WeekEnd: curStart.AddDate(0, 0, 6).Format("2006-01-02"), Currency: p.Currency,
					NetMinor: p.NetMinor - frozen, Orders: p.Orders - forders, Status: "scheduled", Adjusts: p.WeekStart})
			}
			p.NetMinor, p.Orders = frozen, forders
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// ErrNotFound is an event, promoter or link that is not the organiser's.
var ErrNotFound = errors.New("growth: not found")

// EventCurrency checks that an event is the organiser's (row-level security on control.events: an
// event of another organiser is not found) and returns its brand's currency.
func (s *Service) EventCurrency(ctx context.Context, org, eventID string) (string, error) {
	var cur string
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select b.currency from control.events e join control.brands b on b.id = e.brand_id and b.organiser_id = e.organiser_id where e.id = $1`, eventID).Scan(&cur)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return cur, err
}
