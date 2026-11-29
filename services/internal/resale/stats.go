package resale

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/db"
)

// Stats are an event's resale, transfer, waitlist and upgrade figures for its organiser (Studio's
// "Resale and upgrades" panel; review 15).
type Stats struct {
	Listed              int    `json:"listed"`
	Sold                int    `json:"sold"`
	PayoutsMinor        int64  `json:"payoutsMinor"`
	FeesMinor           int64  `json:"feesMinor"`
	Transfers           int    `json:"transfers"`
	PendingTransfers    int    `json:"pendingTransfers"`
	Waiting             int    `json:"waiting"`
	Allocated           int    `json:"allocated"`
	FailedCaptures      int    `json:"failedCaptures"`
	Upgrades            int    `json:"upgrades"`
	UpgradeRevenueMinor int64  `json:"upgradeRevenueMinor"`
	Currency            string `json:"currency"`
}

// StatsFor counts an event's figures (row-level security keeps them to the organiser).
func (s *Service) StatsFor(ctx context.Context, org, eventID string) (*Stats, error) {
	out := &Stats{}
	err := db.WithTx(ctx, s.Pool, db.RoleCore, org, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select count(*) filter (where state = 'listed'), count(*) filter (where state = 'sold'),
			coalesce(sum(price_minor - fee_minor) filter (where state = 'sold'), 0), coalesce(sum(fee_minor) filter (where state = 'sold'), 0)
			from sales.resale_listings where event_id = $1`, eventID).Scan(&out.Listed, &out.Sold, &out.PayoutsMinor, &out.FeesMinor); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `select count(*) filter (where state = 'accepted'), count(*) filter (where state = 'pending' and expires_at > now())
			from sales.ticket_transfers where event_id = $1`, eventID).Scan(&out.Transfers, &out.PendingTransfers); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `select count(*) filter (where state in ('waiting', 'allocating')), count(*) filter (where state = 'allocated'),
			count(*) filter (where state = 'failed' and reason = 'capture_failed')
			from sales.waitlist_entries where event_id = $1`, eventID).Scan(&out.Waiting, &out.Allocated, &out.FailedCaptures); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `select count(*), coalesce(sum(total_minor), 0), coalesce(max(currency), '')
			from sales.orders where event_id = $1 and kind = 'upgrade' and state = 'issued'`, eventID).Scan(&out.Upgrades, &out.UpgradeRevenueMinor, &out.Currency); err != nil {
			return err
		}
		if out.Currency == "" {
			return tx.QueryRow(ctx, "select coalesce(max(currency), 'RON') from sales.orders where event_id = $1", eventID).Scan(&out.Currency)
		}
		return nil
	})
	return out, err
}
