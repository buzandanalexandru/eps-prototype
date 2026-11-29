package growth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// The sales roll-up (design D2, D3). An order's contribution is a pure function of the order:
// counted while it is paid or issued (a refund or a cancelled plan takes it out again), bucketed by
// the hour it was paid, its shop, its promoter and its kind. Applying an order recomputes that
// contribution from the order row under a lock on its roll-up row and adds only the difference,
// so a redelivered event, a claimed retry (XAUTOCLAIM) or two consumers racing change nothing:
// the second sees the state it already recorded. The backstop and the cold-start backfill apply
// every recently paid order whose recorded state differs from the order's.

// Money in the roll-up, per kind of order (organiser-dashboard spec):
//   - sale:    gross = the all-in amount paid (after any discount), fee = gross − the organiser's
//     share (the platform fee recorded on the order at sale time), net = the organiser's share;
//     tickets = units of ticket products (add-ons are not tickets).
//   - upgrade: the same formula over the upgrade's price; no new tickets.
//   - resale:  gross = what the buyer paid (secondary volume), fee = 0, net = the organiser's
//     published resale fee kept from the seller's payout; no new tickets.
// Rehearsal orders count under their source event with simulated = true.

type rollupKey struct {
	Event     string  `json:"e"`
	Hour      string  `json:"h"`
	Kind      string  `json:"k"`
	Simulated bool    `json:"s"`
	Channel   string  `json:"c"`
	Product   *string `json:"p,omitempty"`
	Promoter  *string `json:"m,omitempty"`
	Currency  string  `json:"cur"`
}

type rollupVals struct {
	Orders   int64 `json:"o"`
	Tickets  int64 `json:"t"`
	Gross    int64 `json:"g"`
	Fee      int64 `json:"f"`
	Net      int64 `json:"n"`
	Discount int64 `json:"d"`
}

type rollupRow struct {
	rollupKey
	rollupVals
}

func (k rollupKey) id() string {
	p, m := "", ""
	if k.Product != nil {
		p = *k.Product
	}
	if k.Promoter != nil {
		m = *k.Promoter
	}
	sim := "0"
	if k.Simulated {
		sim = "1"
	}
	return k.Event + "|" + k.Hour + "|" + k.Kind + "|" + sim + "|" + k.Channel + "|" + p + "|" + m + "|" + k.Currency
}

var (
	rollupApplied = metrics.NewCounter("eps_rollup_orders_applied_total", "Orders whose roll-up contribution changed.")
	rollupSkipped = metrics.NewCounter("eps_rollup_orders_unchanged_total", "Order events the roll-up had already counted (redeliveries).")
)

// Counted reports whether an order in this state counts toward the figures.
func Counted(state string) bool { return state == checkout.Paid || state == checkout.Issued }

// contribution is what an order adds to the hourly buckets.
func contribution(o *checkout.Order, event string, resaleFee int64, addOns map[string]bool) []rollupRow {
	if !Counted(o.State) || o.PaidAt == nil {
		return nil
	}
	hour := o.PaidAt.UTC().Truncate(time.Hour).Format(time.RFC3339)
	ch := ""
	if o.Channel != nil {
		ch = *o.Channel
	}
	base := rollupKey{Event: event, Hour: hour, Kind: o.Kind, Simulated: o.Rehearsal, Channel: ch, Promoter: o.PromoterID, Currency: o.Currency}
	if base.Kind == "" {
		base.Kind = checkout.KindSale
	}
	whole := rollupVals{Orders: 1, Gross: o.TotalMinor, Discount: o.DiscountMinor}
	switch base.Kind {
	case checkout.KindResale:
		whole.Net = resaleFee
	default:
		whole.Net = o.OrganiserNetMinor
		whole.Fee = o.TotalMinor - o.OrganiserNetMinor
	}
	out := []rollupRow{}
	if base.Kind == checkout.KindSale {
		byProduct := map[string]*rollupVals{}
		var order []string
		for _, l := range o.Lines {
			v, ok := byProduct[l.ProductID]
			if !ok {
				v = &rollupVals{Orders: 1}
				byProduct[l.ProductID] = v
				order = append(order, l.ProductID)
			}
			q := int64(l.Qty)
			v.Tickets += q
			v.Gross += l.UnitAllInMinor * q
			v.Fee += (l.UnitAllInMinor - l.UnitOrganiserNetMinor) * q
			v.Net += l.UnitOrganiserNetMinor * q
			v.Discount += l.UnitDiscountMinor * q
		}
		for _, id := range order {
			pid := id
			k := base
			k.Product = &pid
			k.Promoter = nil // line rows are per product; the leaderboard reads whole orders
			out = append(out, rollupRow{k, *byProduct[id]})
		}
		whole.Tickets = ticketsOf(o, addOns)
	}
	out = append(out, rollupRow{base, whole})
	return out
}

// ticketsOf counts the units of ticket products: add-ons (told apart by the order's snapshot) are
// not tickets.
func ticketsOf(o *checkout.Order, addOns map[string]bool) int64 {
	var n int64
	for _, l := range o.Lines {
		if l.IsTicket != nil {
			if !*l.IsTicket {
				continue
			}
		} else if addOns[l.ProductID] {
			continue
		}
		n += int64(l.Qty)
	}
	return n
}

// Applier recomputes orders' contributions (the worker's growth-rollups consumer, its backstop and
// the backfill).
type Applier struct {
	Svc   *Service
	Snaps checkout.SnapshotSource
	Log   *slog.Logger
}

var (
	rollupLagMs    atomic.Int64
	rollupDrift    = metrics.NewCounter("eps_rollup_drift_found_total", "Orders the roll-up's backstop or backfill found missing or stale and applied.")
	rollupSkippedP = metrics.NewCounter("eps_rollup_orders_skipped_total", "Orders the backstop skipped after an error (logged; retried on a later pass).")
	rollupNoSnap   = metrics.NewCounter("eps_rollup_snapshot_missing_total", "Orders without ticket flags whose snapshot is gone: every unit counted as a ticket.")
)

func init() {
	metrics.NewGauge("eps_rollup_lag_seconds", func() float64 { return float64(rollupLagMs.Load()) / 1000 })
}

func rollupEvent(typ string) bool {
	switch typ {
	case "order.paid", "order.issued", "order.refunded", "order.cancelled":
		return true
	}
	return false
}

func orderIDOf(e outbox.Envelope) string {
	var p struct {
		OrderID string `json:"orderId"`
	}
	if json.Unmarshal(e.Payload, &p) != nil {
		return ""
	}
	return p.OrderID
}

// Handle is the consumer's handler for one event.
func (a *Applier) Handle(ctx context.Context, e outbox.Envelope) error {
	return a.HandleBatch(ctx, []outbox.Envelope{e})
}

// HandleBatch applies a read of order events at once: one transaction per organiser for all its
// orders (step 10 review: throughput), and records the stream lag.
func (a *Applier) HandleBatch(ctx context.Context, es []outbox.Envelope) error {
	byOrg := map[string][]string{}
	var oldest time.Time
	for _, e := range es {
		if !rollupEvent(e.Type) {
			continue
		}
		if id := orderIDOf(e); id != "" {
			byOrg[e.OrganiserID] = append(byOrg[e.OrganiserID], id)
		}
		if oldest.IsZero() || e.OccurredAt.Before(oldest) {
			oldest = e.OccurredAt
		}
	}
	orgs := make([]string, 0, len(byOrg))
	for org := range byOrg {
		orgs = append(orgs, org)
	}
	sort.Strings(orgs)
	for _, org := range orgs {
		if _, err := a.ApplyMany(ctx, org, byOrg[org]); err != nil {
			return err
		}
	}
	if !oldest.IsZero() {
		rollupLagMs.Store(time.Since(oldest).Milliseconds())
	}
	return nil
}

// Apply recomputes one order's contribution and adds the difference; it reports whether anything
// changed.
func (a *Applier) Apply(ctx context.Context, org, orderID string) (bool, error) {
	n, err := a.ApplyMany(ctx, org, []string{orderID})
	return n > 0, err
}

// addOnsOf reads, for orders whose lines carry no ticket flag (held before step 10), which of their
// products are add-ons, from their snapshots (read before the transaction so it never holds a
// connection while the store may need one). A snapshot that is gone (a reset rehearsal) is
// permanent: every unit of that order counts as a ticket, logged, and the order is never retried.
func (a *Applier) addOnsOf(ctx context.Context, org string, ids []string) (map[string]bool, error) {
	addOns := map[string]bool{}
	if a.Snaps == nil {
		return addOns, nil
	}
	type ev struct {
		id      string
		version int
	}
	var need []ev
	err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select distinct o.event_id::text, o.snapshot_version from sales.orders o
			where o.id = any($1::uuid[]) and o.kind = 'sale' and exists (select 1 from sales.order_lines l where l.order_id = o.id and l.unit_is_ticket is null)`, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e ev
			if err := rows.Scan(&e.id, &e.version); err != nil {
				return err
			}
			need = append(need, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	for _, e := range need {
		snap, err := a.Snaps.LoadVersion(ctx, e.id, e.version)
		if errors.Is(err, snapshot.ErrNotFound) {
			rollupNoSnap.Inc()
			if a.Log != nil {
				a.Log.Warn("roll-up: snapshot gone, counting every unit as a ticket", "organiser", org, "event", e.id, "version", e.version)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, p := range snap.Products {
			if p.Type == "add_on" {
				addOns[p.ProductID] = true
			}
		}
	}
	return addOns, nil
}

// ApplyMany recomputes the contributions of an organiser's orders in one transaction, under the
// organiser's roll-up lock (a rebuild never interleaves), and adds the summed differences with one
// upsert per bucket, in a fixed key order. It returns how many orders changed.
func (a *Applier) ApplyMany(ctx context.Context, org string, ids []string) (int, error) {
	seen := map[string]bool{}
	uniq := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	sort.Strings(uniq)
	if len(uniq) == 0 {
		return 0, nil
	}
	addOns, err := a.addOnsOf(ctx, org, uniq)
	if err != nil {
		return 0, err
	}
	changed := 0
	err = db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('eps-rollup:' || $1, 0))`, org); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into sales.rollup_orders (organiser_id, order_id, state)
			select $1, x, '' from unnest($2::uuid[]) x on conflict do nothing`, org, uniq); err != nil {
			return err
		}
		type rec struct {
			state string
			rows  []byte
		}
		recs := map[string]rec{}
		rr, err := tx.Query(ctx, `select order_id::text, state, rows from sales.rollup_orders where order_id = any($1::uuid[]) order by order_id for update`, uniq)
		if err != nil {
			return err
		}
		for rr.Next() {
			var id string
			var r rec
			if err := rr.Scan(&id, &r.state, &r.rows); err != nil {
				rr.Close()
				return err
			}
			recs[id] = r
		}
		rr.Close()
		if err := rr.Err(); err != nil {
			return err
		}
		orders, err := checkout.LoadManyTx(ctx, tx, uniq)
		if err != nil {
			return err
		}
		var events, listings []string
		for _, o := range orders {
			if o.Rehearsal {
				events = append(events, o.EventID)
			}
			if o.Kind == checkout.KindResale && o.ListingID != nil {
				listings = append(listings, *o.ListingID)
			}
		}
		source := map[string]string{}
		if len(events) > 0 {
			sr, err := tx.Query(ctx, `select distinct event_id::text, rehearsal_of_event::text from sales.sales where event_id = any($1::uuid[]) and rehearsal_of_event is not null`, events)
			if err != nil {
				return err
			}
			for sr.Next() {
				var e, src string
				if err := sr.Scan(&e, &src); err != nil {
					sr.Close()
					return err
				}
				source[e] = src
			}
			sr.Close()
		}
		fees := map[string]int64{}
		if len(listings) > 0 {
			fr, err := tx.Query(ctx, `select id::text, fee_minor from sales.resale_listings where id = any($1::uuid[])`, listings)
			if err != nil {
				return err
			}
			for fr.Next() {
				var id string
				var f int64
				if err := fr.Scan(&id, &f); err != nil {
					fr.Close()
					return err
				}
				fees[id] = f
			}
			fr.Close()
		}
		var old, next []rollupRow
		var upd []string
		var states []string
		var rowsJSON []string
		for _, id := range uniq {
			o := orders[id]
			r := recs[id]
			if o == nil || r.state == o.State {
				rollupSkipped.Inc()
				continue
			}
			event := o.EventID
			if o.Rehearsal && source[o.EventID] != "" {
				event = source[o.EventID]
			}
			var fee int64
			if o.ListingID != nil {
				fee = fees[*o.ListingID]
			}
			var prev []rollupRow
			_ = json.Unmarshal(r.rows, &prev)
			cur := contribution(o, event, fee, addOns)
			old = append(old, prev...)
			next = append(next, cur...)
			nb := []byte("[]")
			if len(cur) > 0 {
				nb, _ = json.Marshal(cur)
			}
			upd, states, rowsJSON = append(upd, id), append(states, o.State), append(rowsJSON, string(nb))
		}
		if len(upd) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `update sales.rollup_orders r set state = x.state, rows = x.rows::jsonb, updated_at = now()
			from unnest($1::uuid[], $2::text[], $3::text[]) as x(id, state, rows) where r.order_id = x.id`, upd, states, rowsJSON); err != nil {
			return err
		}
		// The bucket upserts last (the hot rows are held for the shortest time).
		if err := applyDiff(ctx, tx, org, old, next); err != nil {
			return err
		}
		changed = len(upd)
		return nil
	})
	if err == nil && changed > 0 {
		rollupApplied.Add(int64(changed))
	}
	return changed, err
}

// applyDiff adds next − old to the hourly buckets, in a fixed key order (no deadlock between two
// orders touching the same buckets).
func applyDiff(ctx context.Context, tx pgx.Tx, org string, old, next []rollupRow) error {
	diff := map[string]*rollupRow{}
	add := func(r rollupRow, sign int64) {
		id := r.id()
		d, ok := diff[id]
		if !ok {
			d = &rollupRow{rollupKey: r.rollupKey}
			diff[id] = d
		}
		d.Orders += sign * r.Orders
		d.Tickets += sign * r.Tickets
		d.Gross += sign * r.Gross
		d.Fee += sign * r.Fee
		d.Net += sign * r.Net
		d.Discount += sign * r.Discount
	}
	for _, r := range old {
		add(r, -1)
	}
	for _, r := range next {
		add(r, 1)
	}
	ids := make([]string, 0, len(diff))
	for id := range diff {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		d := diff[id]
		if d.rollupVals == (rollupVals{}) {
			continue
		}
		hour, err := time.Parse(time.RFC3339, d.Hour)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into sales.rollup_hourly (organiser_id, event_id, hour, kind, simulated, channel, product_id, promoter_id, currency,
				orders, tickets, gross_minor, fee_minor, net_minor, discount_minor)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			on conflict on constraint rollup_hourly_key do update set orders = rollup_hourly.orders + excluded.orders,
				tickets = rollup_hourly.tickets + excluded.tickets, gross_minor = rollup_hourly.gross_minor + excluded.gross_minor,
				fee_minor = rollup_hourly.fee_minor + excluded.fee_minor, net_minor = rollup_hourly.net_minor + excluded.net_minor,
				discount_minor = rollup_hourly.discount_minor + excluded.discount_minor`,
			org, d.Event, hour, d.Kind, d.Simulated, d.Channel, d.Product, d.Promoter, d.Currency,
			d.Orders, d.Tickets, d.Gross, d.Fee, d.Net, d.Discount); err != nil {
			return err
		}
	}
	return nil
}

// Drift applies orders changed since `since` whose recorded state differs from theirs (lost events,
// a cold start), after cursor, at most limit; it returns the last order id seen ("" when done) and
// how many changed. An order that fails is logged and skipped (the cursor moves past it, so one bad
// order never stops the backfill), and found again by a later pass.
func (a *Applier) Drift(ctx context.Context, since time.Time, after string, limit int) (string, int, error) {
	type item struct{ org, id string }
	var items []item
	err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, "", func(tx pgx.Tx) error {
		var cur *string
		if after != "" {
			cur = &after
		}
		rows, err := tx.Query(ctx, `select organiser_id::text, order_id::text from sales.rollup_drift($1, $2::uuid, $3)`, since, cur, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.org, &it.id); err != nil {
				return err
			}
			items = append(items, it)
		}
		return rows.Err()
	})
	if err != nil {
		return after, 0, err
	}
	byOrg := map[string][]string{}
	for _, it := range items {
		byOrg[it.org] = append(byOrg[it.org], it.id)
	}
	n := 0
	for org, ids := range byOrg {
		c, err := a.ApplyMany(ctx, org, ids)
		if err != nil {
			// One at a time, skipping the ones that fail.
			for _, id := range ids {
				ch, err := a.Apply(ctx, org, id)
				if err != nil {
					rollupSkippedP.Inc()
					if a.Log != nil {
						a.Log.Warn("roll-up: order skipped", "organiser", org, "order", id, "error", err.Error())
					}
					continue
				}
				if ch {
					n++
				}
			}
			continue
		}
		n += c
	}
	rollupDrift.Add(int64(n))
	if len(items) < limit {
		return "", n, nil
	}
	return items[len(items)-1].id, n, nil
}

// Rebuild drops an organiser's roll-up and recomputes it from its orders (a repair; the backfill
// then fills it).
func (a *Applier) Rebuild(ctx context.Context, org string) (int, error) {
	if err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('eps-rollup:' || $1, 0))`, org); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "delete from sales.rollup_hourly"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "delete from sales.rollup_orders")
		return err
	}); err != nil {
		return 0, err
	}
	total, cursor := 0, ""
	for {
		next, n, err := a.Drift(ctx, time.Time{}, cursor, 500)
		total += n
		if err != nil || next == "" {
			return total, err
		}
		cursor = next
	}
}

// Run is the backstop: once at the start a full backfill (every paid order without its
// contribution), then every interval the orders paid in the last 48 hours, at most 500 a tick.
func (a *Applier) Run(ctx context.Context, every time.Duration) {
	cursor, full := "", true
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		since := time.Now().Add(-48 * time.Hour)
		if full {
			since = time.Time{}
		}
		next, n, err := a.Drift(ctx, since, cursor, 500)
		backfill := full
		switch {
		case err != nil:
			if ctx.Err() == nil && a.Log != nil {
				a.Log.Warn("roll-up backstop", "error", err.Error())
			}
		case next == "":
			cursor, full = "", false
		default:
			cursor = next
		}
		if n > 0 && a.Log != nil {
			a.Log.Info("roll-up backstop applied orders", "orders", n, "backfill", backfill)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
