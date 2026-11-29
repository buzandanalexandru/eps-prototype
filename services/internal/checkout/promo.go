package checkout

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// Promo resolves promo, influencer and access codes and tracked links at hold time (step 10,
// promoter-hub and sales-channels). Nil means no codes, links or access-only shops.
type Promo interface {
	// Resolve checks a typed code (read only: window, disabled, kind) and resolves a tracked link's
	// ref, for an event (a rehearsal names its source event). A ref that does not resolve is
	// ignored; a code that does not resolve is an error. Nil when neither is given.
	Resolve(ctx context.Context, org, eventID, code, ref string, now time.Time) (*Promotion, error)
	// ClaimTx checks the code's usage limit under its row lock inside the order's insert
	// transaction, before the order row is inserted (the lock is held until it commits).
	ClaimTx(ctx context.Context, tx pgx.Tx, p *Promotion, orderID string) error
}

// Promotion is what a code and a link decide for one hold.
type Promotion struct {
	// The typed code (empty without one).
	CodeID string
	Code   string
	Kind   string // discount | access
	// Discount: a percentage (basis points) or an amount off each eligible unit.
	PercentBps  int
	AmountMinor int64
	// Products the discount applies to (empty: every ticket product, add-ons excluded).
	ProductIDs []string
	// Access codes: the shop they open and the hidden products they unlock.
	Shop           string
	UnlockProducts []string
	MaxUses        *int
	// Attribution, decided once: a promoter's code wins over a link; a plain code keeps the link's.
	PromoterID string
	Source     string // code | link | ""
	LinkID     string
}

// Unlocks reports whether the access code unlocks a hidden product.
func (p *Promotion) Unlocks(productID string) bool {
	if p == nil || p.Kind != "access" {
		return false
	}
	for _, id := range p.UnlockProducts {
		if id == productID {
			return true
		}
	}
	return false
}

// OpensShop reports whether the access code opens an access-only shop.
func (p *Promotion) OpensShop(slug string) bool {
	return p != nil && p.Kind == "access" && p.Shop != "" && p.Shop == slug
}

// UnitDiscount is the discount on one unit of a product at a price step (0 when the code gives
// none for it). It never exceeds the organiser's own share of the unit (so the fan's price stays at
// or above the platform fee, never below zero) nor the face value.
func (p *Promotion) UnitDiscount(prod *snapshot.Product, st snapshot.PriceStep) int64 {
	if p == nil || p.Kind != "discount" || prod == nil {
		return 0
	}
	if len(p.ProductIDs) > 0 {
		ok := false
		for _, id := range p.ProductIDs {
			if id == prod.ProductID {
				ok = true
			}
		}
		if !ok {
			return 0
		}
	} else if prod.Type == "add_on" {
		return 0
	}
	var d int64
	if p.PercentBps > 0 {
		d = st.AllInMinor * int64(p.PercentBps) / 10000
	} else {
		d = p.AmountMinor
	}
	max := st.OrganiserNetMinor
	if st.FaceMinor < max {
		max = st.FaceMinor
	}
	if max < 0 {
		max = 0
	}
	if d > max {
		d = max
	}
	if d < 0 {
		d = 0
	}
	return d
}

// CodeEvent is the event whose codes and links a snapshot's sale uses (a rehearsal: its source).
func CodeEvent(s *snapshot.Snapshot) string {
	if s.Rehearsal && s.RehearsalOf != "" {
		return s.RehearsalOf
	}
	return s.EventID
}
