package growth_test

import (
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/apperr"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/salestest"
)

// withShops publishes the sale with a VIP shop (GA Plus only) and an access-only partner shop, which
// lists no public product: it sells the hidden Crew product its access code unlocks (step 10
// review: an access-only shop's products are hidden, so no other shop sells them without a code).
func withShops(t *testing.T, r *rig) {
	t.Helper()
	r.sale.Publish(t, func(doc map[string]any) {
		doc["rules"].(map[string]any)["shops"] = []any{
			map[string]any{"slug": "vip", "name": map[string]string{"ro": "VIP", "en": "VIP"}, "productIds": []string{salestest.ProductPlus}, "accessCode": false},
			map[string]any{"slug": "partner", "name": map[string]string{"ro": "Partener", "en": "Partner"}, "productIds": []string{}, "accessCode": true},
		}
	})
}

// Scenario "VIP shop on the same event": the VIP shop sells only its products and records the
// shop on the order; the main shop is unchanged (no shop recorded).
func TestShopSellsOnlyItsProductsAndRecordsTheChannel(t *testing.T) {
	r := newRig(t, 100, 100)
	withShops(t, r)
	req := r.req(item(salestest.ProductGA, 1))
	req.Shop = "vip"
	if _, err := r.hold(t, req); code(err) != apperr.ShopProduct {
		t.Fatalf("GA in the VIP shop: %v", err)
	}
	req = r.req(item(salestest.ProductPlus, 1))
	req.Shop = "vip"
	o, err := r.hold(t, req)
	if err != nil || o.Channel == nil || *o.Channel != "vip" {
		t.Fatalf("VIP hold: %v %+v", err, o)
	}
	main, err := r.hold(t, r.req(item(salestest.ProductGA, 1), item(salestest.ProductPlus, 1)))
	if err != nil || main.Channel != nil {
		t.Fatalf("main shop: %v", err)
	}
	req = r.req(item(salestest.ProductGA, 1))
	req.Shop = "nosuch"
	if _, err := r.hold(t, req); code(err) != apperr.ShopUnknown {
		t.Fatalf("unknown shop: %v", err)
	}
}

// Scenario "Partner shop without a code": the access-only shop refuses a hold without its access
// code (and with another shop's or a discount code), and holds with it.
func TestAccessOnlyShopNeedsItsCode(t *testing.T) {
	r := newRig(t, 100, 100)
	withShops(t, r)
	r.code(t, growth.NewCode{Code: "EMAG-PARTNER", Kind: "access", Shop: sp("partner"), UnlockProducts: []string{salestest.ProductHidden}})
	r.code(t, growth.NewCode{Code: "VIP-ACCESS", Kind: "access", Shop: sp("vip")})
	r.code(t, growth.NewCode{Code: "SUMMER5", Kind: "discount", PercentBps: ip(500)})
	for _, c := range []string{"", "VIP-ACCESS", "SUMMER5"} {
		req := r.req(item(salestest.ProductHidden, 1))
		req.Shop, req.PromoCode = "partner", c
		if _, err := r.hold(t, req); code(err) != apperr.ShopCodeRequired {
			t.Fatalf("code %q: %v", c, err)
		}
	}
	// The partner's product is hidden: the main shop never sells it without the code.
	if _, err := r.hold(t, r.req(item(salestest.ProductHidden, 1))); code(err) != apperr.HoldInvalid {
		t.Fatalf("hidden partner product in the main shop: %v", err)
	}
	// The partner shop sells only what its code unlocks (a public product is not its own).
	req := r.req(item(salestest.ProductGA, 1))
	req.Shop, req.PromoCode = "partner", "EMAG-PARTNER"
	if _, err := r.hold(t, req); code(err) != apperr.ShopProduct {
		t.Fatalf("GA in the partner shop: %v", err)
	}
	req = r.req(item(salestest.ProductHidden, 1))
	req.Shop, req.PromoCode = "partner", "emag-partner"
	o, err := r.hold(t, req)
	if err != nil || *o.Channel != "partner" {
		t.Fatalf("with the code: %v", err)
	}
}

// Scenario "Pool sold out through the partner shop": shops draw on the same pools, so the last
// units sold through one shop are gone in every shop (no oversell across shops).
func TestShopsShareCapacity(t *testing.T) {
	r := newRig(t, 3, 100)
	withShops(t, r)
	r.code(t, growth.NewCode{Code: "EMAG-PARTNER", Kind: "access", Shop: sp("partner"), UnlockProducts: []string{salestest.ProductHidden}})
	req := r.req(item(salestest.ProductHidden, 3))
	req.Shop, req.PromoCode = "partner", "EMAG-PARTNER"
	o, err := r.hold(t, req)
	if err != nil {
		t.Fatal(err)
	}
	r.pay(t, o)
	// GA Plus draws on Arena too: sold out in the VIP shop and in the main shop.
	vip := r.req(item(salestest.ProductPlus, 1))
	vip.Shop = "vip"
	if _, err := r.hold(t, vip); code(err) != apperr.HoldSoldOut {
		t.Fatalf("VIP after the partner sold out: %v", err)
	}
	if _, err := r.hold(t, r.req(item(salestest.ProductGA, 1))); code(err) != apperr.HoldSoldOut {
		t.Fatalf("main shop after the partner sold out: %v", err)
	}
}
