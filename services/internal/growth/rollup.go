package growth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
	"github.com/buzandanalexandru/eps-prototype/services/internal/metrics"
	"github.com/buzandanalexandru/eps-prototype/services/internal/outbox"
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
		if addOns[l.ProductID] {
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

// Handle is the consumer's handler: order events (re)apply their order.
func (a *Applier) Handle(ctx context.Context, e outbox.Envelope) error {
	switch e.Type {
	case "order.paid", "order.issued", "order.refunded", "order.cancelled":
	default:
		return nil
	}
	var p struct {
		OrderID string `json:"orderId"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || p.OrderID == "" {
		return nil
	}
	_, err := a.Apply(ctx, e.OrganiserID, p.OrderID)
	return err
}

// Apply recomputes one order's contribution and adds the difference; it reports whether anything
// changed.
func (a *Applier) Apply(ctx context.Context, org, orderID string) (bool, error) {
	// The order's product types (add-ons are not tickets) come from its snapshot, read before the
	// transaction so it never holds a connection while the store may need one. Lines and versions
	// never change, so this read needs no lock.
	addOns := map[string]bool{}
	if a.Snaps != nil {
		var event string
		var version int
		var kind string
		err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select event_id::text, snapshot_version, kind from sales.orders where id = $1`, orderID).Scan(&event, &version, &kind)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if kind == checkout.KindSale {
			snap, err := a.Snaps.LoadVersion(ctx, event, version)
			if err != nil {
				return false, err // retried: tickets are never counted from a guess
			}
			for _, p := range snap.Products {
				if p.Type == "add_on" {
					addOns[p.ProductID] = true
				}
			}
		}
	}
	changed := false
	err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `insert into sales.rollup_orders (organiser_id, order_id, state) values ($1, $2, '') on conflict do nothing`, org, orderID); err != nil {
			return err
		}
		var recState string
		var recRows []byte
		if err := tx.QueryRow(ctx, `select state, rows from sales.rollup_orders where order_id = $1 for update`, orderID).Scan(&recState, &recRows); err != nil {
			return err
		}
		o, err := checkout.LoadTx(ctx, tx, orderID, false)
		if errors.Is(err, checkout.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if recState == o.State {
			rollupSkipped.Inc()
			return nil
		}
		event := o.EventID
		if o.Rehearsal {
			var src *string
			if err := tx.QueryRow(ctx, `select rehearsal_of_event::text from sales.sales where event_id = $1 and rehearsal_of_event is not null limit 1`, o.EventID).Scan(&src); err == nil && src != nil {
				event = *src
			}
		}
		var fee int64
		if o.Kind == checkout.KindResale && o.ListingID != nil {
			if err := tx.QueryRow(ctx, `select fee_minor from sales.resale_listings where id = $1`, *o.ListingID).Scan(&fee); err != nil {
				return err
			}
		}
		var old []rollupRow
		_ = json.Unmarshal(recRows, &old)
		next := contribution(o, event, fee, addOns)
		if err := applyDiff(ctx, tx, org, old, next); err != nil {
			return err
		}
		nb := []byte("[]")
		if len(next) > 0 {
			nb, _ = json.Marshal(next)
		}
		if _, err := tx.Exec(ctx, `update sales.rollup_orders set state = $2, rows = $3, updated_at = now() where order_id = $1`, orderID, o.State, nb); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err == nil && changed {
		rollupApplied.Inc()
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

// Drift applies orders paid since `since` whose recorded state differs from theirs (lost events,
// a cold start), after cursor, at most limit; it returns the last order id seen ("" when done) and
// how many changed.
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
	n := 0
	for _, it := range items {
		ch, err := a.Apply(ctx, it.org, it.id)
		if err != nil {
			return after, n, err
		}
		if ch {
			n++
		}
	}
	if len(items) < limit {
		return "", n, nil
	}
	return items[len(items)-1].id, n, nil
}

// Rebuild drops an organiser's roll-up and recomputes it from its orders (a repair; the backfill
// then fills it).
func (a *Applier) Rebuild(ctx context.Context, org string) (int, error) {
	if err := db.WithTx(ctx, a.Svc.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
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
