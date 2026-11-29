// Package snapshot reads the immutable sale snapshots the control plane compiles at publish time
// (P1, design D3.2 to D3.4): the Go mirror of apps/web/src/lib/snapshot/types.ts, a loader that
// reads only published snapshots through control.live_snapshot(), caches them in Redis and in
// process and checks their content hash, and the public availability answer per event.
package snapshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// SchemaVersion is the snapshot document version this package reads.
const SchemaVersion = 1

// L10n is fan-facing text in each shop language.
type L10n struct {
	RO string `json:"ro"`
	EN string `json:"en"`
}

// PriceStep is one rung of a product's price ladder with its precomputed amounts.
type PriceStep struct {
	Index             int     `json:"index"`
	Mode              string  `json:"mode"` // by_date | by_sales
	FromAt            *string `json:"fromAt"`
	AfterSold         *int64  `json:"afterSold"`
	FaceMinor         int64   `json:"faceMinor"`
	AllInMinor        int64   `json:"allInMinor"`
	FanFeeMinor       int64   `json:"fanFeeMinor"`
	OrganiserNetMinor int64   `json:"organiserNetMinor"`
}

// Instalments are a product's instalment settings (amounts derive from the all-in price).
type Instalments struct {
	DepositMinor *int64 `json:"depositMinor"`
	DepositBps   *int64 `json:"depositBps"`
	MonthlyCount int    `json:"monthlyCount"`
	DayOfMonth   int    `json:"dayOfMonth"`
	LastDueBy    string `json:"lastDueBy"`
}

// Product is a sellable product as published.
type Product struct {
	ProductID   string          `json:"productId"`
	Type        string          `json:"type"`
	Name        L10n            `json:"name"`
	Perks       []L10n          `json:"perks"`
	Zone        *string         `json:"zone"`
	Config      json.RawMessage `json:"config"`
	Named       bool            `json:"named"`
	SalesFrom   *string         `json:"salesFrom"`
	SalesUntil  *string         `json:"salesUntil"`
	Visible     bool            `json:"visible"`
	MaxPerOrder int             `json:"maxPerOrder"`
	SortOrder   int             `json:"sortOrder"`
	PoolIDs     []string        `json:"poolIds"`
	Requires    []string        `json:"requires"`
	PriceSteps  []PriceStep     `json:"priceSteps"`
	Instalments *Instalments    `json:"instalments"`
	// Step 7 (optional; absent in snapshots published before it): the personalisation and online
	// check-in deadlines and the late check-in fee with its all-in amounts.
	PersonaliseBy *string  `json:"personaliseBy,omitempty"`
	CheckinBy     *string  `json:"checkinBy,omitempty"`
	LateCheckin   *LateFee `json:"lateCheckin,omitempty"`
}

// LateFee is a product's late check-in fee, priced like a price step.
type LateFee struct {
	FaceMinor         int64 `json:"faceMinor"`
	AllInMinor        int64 `json:"allInMinor"`
	FanFeeMinor       int64 `json:"fanFeeMinor"`
	OrganiserNetMinor int64 `json:"organiserNetMinor"`
}

// PoolInstance is one capacity counter (event, day or slot).
type PoolInstance struct {
	InstanceID string  `json:"instanceId"`
	Date       *string `json:"date"`
	SlotStart  *string `json:"slotStart"`
	Capacity   int64   `json:"capacity"`
}

// Pool is a capacity pool expanded into its instances.
type Pool struct {
	PoolID    string         `json:"poolId"`
	Name      string         `json:"name"`
	Scope     string         `json:"scope"`
	Instances []PoolInstance `json:"instances"`
}

// Venue is where the event takes place.
type Venue struct {
	Name    string   `json:"name"`
	Address string   `json:"address"`
	Lat     *float64 `json:"lat"`
	Lng     *float64 `json:"lng"`
}

// Event holds what the shop shows about the event.
type Event struct {
	Slug        string `json:"slug"`
	Name        L10n   `json:"name"`
	Description L10n   `json:"description"`
	StartsAt    string `json:"startsAt"`
	EndsAt      string `json:"endsAt"`
	Timezone    string `json:"timezone"`
	Venue       *Venue `json:"venue"`
	Days        []struct {
		Date   string `json:"date"`
		Opens  string `json:"opens"`
		Closes string `json:"closes"`
	} `json:"days"`
	Lineup []struct {
		Date   string `json:"date"`
		Artist string `json:"artist"`
		Stage  string `json:"stage"`
		Starts string `json:"starts"`
		Sample bool   `json:"sample"`
	} `json:"lineup"`
}

// Rules are the event's buying rules.
type Rules struct {
	MinAge          *int `json:"minAge"`
	ConsentUnderAge *int `json:"consentUnderAge"`
	MaxPerAccount   *int `json:"maxPerAccount"`
	// HoldMinutes is how long a checkout hold lasts (5 to 15; step 4).
	HoldMinutes int `json:"holdMinutes"`
	// CheckoutQuestions are the shop's checkout slots at publish (step 4 asks them).
	CheckoutQuestions struct {
		AfterContact []string `json:"afterContact"`
		Consents     []string `json:"consents"`
	} `json:"checkoutQuestions"`
	// Squad is squad buy's switch and window (step 8): nil when the organiser left it off.
	Squad *SquadRule `json:"squad,omitempty"`
	// Resale is the event's resale policy (step 9): nil when resale is off.
	Resale *ResaleRule `json:"resale,omitempty"`
	// Upgrades are the published upgrade paths between the event's products (step 9).
	Upgrades []UpgradePath `json:"upgrades,omitempty"`
	// Shops are the event's extra shops (step 10, B11): each sells a subset of the event's visible
	// products from the same pools, optionally only to holders of an access code for it.
	Shops []Shop `json:"shops,omitempty"`
}

// Shop is one extra shop of an event (step 10): /s/<brand>/<locale>/e/<event>/<slug>.
type Shop struct {
	Slug       string   `json:"slug"`
	Name       L10n     `json:"name"`
	ProductIDs []string `json:"productIds"`
	AccessCode bool     `json:"accessCode"`
}

// ShopBySlug returns the published shop with the slug, or nil.
func (s *Snapshot) ShopBySlug(slug string) *Shop {
	for i := range s.Rules.Shops {
		if s.Rules.Shops[i].Slug == slug {
			return &s.Rules.Shops[i]
		}
	}
	return nil
}

// ResaleRule is face-value resale and transfers on one event (step 9, design D2): listing and
// transfer are possible from OpensAt (or at once) until ClosesAt; FeeMinor is the published resale
// fee per ticket, taken from the seller's payout.
type ResaleRule struct {
	Enabled  bool    `json:"enabled"`
	OpensAt  *string `json:"opensAt,omitempty"`
	ClosesAt string  `json:"closesAt"`
	FeeMinor int64   `json:"feeMinor"`
}

// UpgradePath lets a ticket of one product become another of the same event (step 9, design D9)
// for the difference in all-in price plus the published fee.
type UpgradePath struct {
	FromProductID string `json:"fromProductId"`
	ToProductID   string `json:"toProductId"`
	FeeMinor      int64  `json:"feeMinor"`
}

// OnSaleAt reports whether a product's own sales window (salesFrom, salesUntil) includes t.
func (p *Product) OnSaleAt(t time.Time) bool {
	if from, ok := parseTime(p.SalesFrom); ok && t.Before(from) {
		return false
	}
	if until, ok := parseTime(p.SalesUntil); ok && !t.Before(until) {
		return false
	}
	return true
}

// UpgradesCloseAt is when upgrades close (step 9 review 28): with resale, as resale and transfers
// close; otherwise two hours before the event starts. Zero when unknown.
func (s *Snapshot) UpgradesCloseAt() time.Time {
	if r := s.Rules.Resale; r != nil {
		if c, ok := parseTime(&r.ClosesAt); ok {
			return c
		}
	}
	if st, ok := parseTime(&s.Event.StartsAt); ok {
		return st.Add(-2 * time.Hour)
	}
	return time.Time{}
}

// Open reports whether listing and transfers are possible at t, and the closing time.
func (r *ResaleRule) Open(t time.Time) (bool, time.Time) {
	if r == nil || !r.Enabled {
		return false, time.Time{}
	}
	closes, ok := parseTime(&r.ClosesAt)
	if !ok {
		return false, time.Time{}
	}
	if from, ok := parseTime(r.OpensAt); ok && t.Before(from) {
		return false, closes
	}
	return t.Before(closes), closes
}

// UpgradeFrom lists the published upgrade paths from a product.
func (s *Snapshot) UpgradeFrom(productID string) []UpgradePath {
	var out []UpgradePath
	for _, u := range s.Rules.Upgrades {
		if u.FromProductID == productID && u.ToProductID != productID {
			out = append(out, u)
		}
	}
	return out
}

// SquadRule is squad buy on one event (step 8): on or off, and how long a started squad holds its
// seats (10 minutes to 48 hours).
type SquadRule struct {
	Enabled       bool `json:"enabled"`
	WindowMinutes int  `json:"windowMinutes"`
}

// Fee is the fee policy and platform fee the prices were computed with.
type Fee struct {
	Policy     string `json:"policy"`
	Bps        int64  `json:"bps"`
	FixedMinor int64  `json:"fixedMinor"`
}

// Snapshot is a sale snapshot document (schemaVersion 1).
type Snapshot struct {
	SchemaVersion int    `json:"schemaVersion"`
	SnapshotID    string `json:"snapshotId"`
	OrganiserID   string `json:"organiserId"`
	BrandID       string `json:"brandId"`
	EventID       string `json:"eventId"`
	Version       int    `json:"version"`
	// Rehearsal is set only on the core's copy for a rehearsal event (step 6, RehearsalSource).
	Rehearsal bool `json:"rehearsal,omitempty"`
	// RehearsalOf is the source event of a rehearsal's copy (step 10: its codes, links and figures
	// belong to the real event).
	RehearsalOf string    `json:"rehearsalOf,omitempty"`
	PublishedAt string    `json:"publishedAt"`
	Currency    string    `json:"currency"`
	Timezone    string    `json:"timezone"`
	IsSample    bool      `json:"isSample"`
	Fee         Fee       `json:"fee"`
	Event       Event     `json:"event"`
	Rules       Rules     `json:"rules"`
	Pools       []Pool    `json:"pools"`
	Products    []Product `json:"products"`
}

// Parse decodes a snapshot document and checks the invariants the core relies on: the schema
// version, ids present and every price step's all-in = face + fan fee.
func Parse(doc []byte) (*Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(doc, &s); err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	if err := s.Check(); err != nil {
		return nil, err
	}
	return &s, nil
}

// ErrInvalid is returned for a document that breaks an invariant.
var ErrInvalid = errors.New("snapshot: invalid document")

// Check verifies the invariants of a decoded snapshot.
func (s *Snapshot) Check() error {
	if s.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: schemaVersion %d", ErrInvalid, s.SchemaVersion)
	}
	if s.SnapshotID == "" || s.OrganiserID == "" || s.EventID == "" || s.Version < 1 {
		return fmt.Errorf("%w: missing ids or version", ErrInvalid)
	}
	for _, p := range s.Products {
		if len(p.PriceSteps) == 0 {
			return fmt.Errorf("%w: product %s has no price", ErrInvalid, p.ProductID)
		}
		for _, st := range p.PriceSteps {
			if st.AllInMinor != st.FaceMinor+st.FanFeeMinor {
				return fmt.Errorf("%w: product %s step %d: all-in %d is not face %d + fan fee %d", ErrInvalid, p.ProductID, st.Index, st.AllInMinor, st.FaceMinor, st.FanFeeMinor)
			}
		}
	}
	return nil
}

// Product returns the product with the id, or nil.
func (s *Snapshot) Product(id string) *Product {
	for i := range s.Products {
		if s.Products[i].ProductID == id {
			return &s.Products[i]
		}
	}
	return nil
}

func parseTime(v *string) (time.Time, bool) {
	if v == nil || *v == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, *v)
	return t, err == nil
}
