package growth

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/checkout"
	"github.com/buzandanalexandru/eps-prototype/services/internal/snapshot"
)

// CodeCheck is what the shop's cart shows for a typed code, before any hold: the discounted all-in
// price of each unit of each product at each price step (the price the hold will charge; never the
// discount itself, which would tell the organiser's share when it is capped),
// the shop it opens and the hidden products it unlocks (their public terms only: no organiser
// amounts). The hold checks the code again; this answer promises nothing about stock.
type CodeCheck struct {
	Code        string             `json:"code"`
	Kind        string             `json:"kind"`
	PercentBps  int                `json:"percentBps,omitempty"`
	AmountMinor int64              `json:"amountMinor,omitempty"`
	Shop        string             `json:"shop,omitempty"`
	Prices      map[string][]int64 `json:"prices"`
	Unlocked    []json.RawMessage  `json:"unlocked"`
	// Promoter is true when the code carries a promoter (it decides the attribution).
	Promoter bool `json:"promoter"`
}

// Check validates a code for a live snapshot (a shop's cart).
func (s *Service) Check(ctx context.Context, live *snapshot.Snapshot, code string) (*CodeCheck, error) {
	if NormaliseCode(code) == "" {
		return nil, codeInvalid()
	}
	p, err := s.Resolve(ctx, live.OrganiserID, checkout.CodeEvent(live), code, "", s.now())
	if err != nil {
		return nil, err
	}
	if p == nil || p.CodeID == "" {
		return nil, apperr.New(http.StatusUnprocessableEntity, apperr.CodeInvalid, "This code is not valid for this event.", false)
	}
	out := &CodeCheck{Code: p.Code, Kind: p.Kind, PercentBps: p.PercentBps, AmountMinor: p.AmountMinor, Shop: p.Shop, Prices: map[string][]int64{}, Unlocked: []json.RawMessage{}, Promoter: p.Source == "code"}
	for i := range live.Products {
		pr := &live.Products[i]
		if !pr.Visible && !p.Unlocks(pr.ProductID) {
			continue
		}
		var ps []int64
		any := false
		for _, st := range pr.PriceSteps {
			d := p.UnitDiscount(pr, st)
			if d > 0 {
				any = true
			}
			ps = append(ps, st.AllInMinor-d)
		}
		if any {
			out.Prices[pr.ProductID] = ps
		}
		if !pr.Visible {
			out.Unlocked = append(out.Unlocked, publicProduct(pr))
		}
	}
	return out, nil
}

// publicProduct is a product's snapshot entry without the organiser's side of its prices.
func publicProduct(p *snapshot.Product) json.RawMessage {
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if steps, ok := m["priceSteps"].([]any); ok {
		for _, st := range steps {
			if sm, ok := st.(map[string]any); ok {
				delete(sm, "organiserNetMinor")
			}
		}
	}
	if lc, ok := m["lateCheckin"].(map[string]any); ok {
		delete(lc, "organiserNetMinor")
	}
	out, _ := json.Marshal(m)
	return out
}
