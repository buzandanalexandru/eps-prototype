// Promoter hub spec (the shop's side): a tracked link's ref is kept 7 days per event and the last
// click wins; the cart's all-in total includes a checked code's discount; the hand-off to checkout
// carries the shop in the address and the code only in the tab's storage (the core checks both).
import { describe, expect, it } from "vitest";
import { refFor, rememberRef } from "@/lib/storefront/promo";
import { checkoutHref, total, unitPrice, type PickerCtx } from "@/lib/storefront/picker";
import type { ShopEvent, ShopProduct } from "@/lib/storefront/catalogue";

function jar() {
  const kv = new Map<string, string>();
  return {
    get cookie() {
      return [...kv].map(([k, v]) => `${k}=${v}`).join("; ");
    },
    set cookie(v: string) {
      const [pair, ...attrs] = v.split(";");
      const [k, val] = pair.split("=");
      expect(attrs.join(";")).toContain(`Max-Age=${7 * 86400}`);
      kv.set(k.trim(), val);
    },
  };
}

const EV = "0e000000-0000-4000-8000-000000000001";

describe("tracked links", () => {
  it("keeps the ref per event; the last click wins; a malformed ref is ignored", () => {
    const doc = jar();
    expect(rememberRef(EV, "?ref=anaana1234", doc)).toBe("anaana1234");
    expect(refFor(EV, doc)).toBe("anaana1234");
    expect(rememberRef(EV, "?ref=bogdan5678", doc)).toBe("bogdan5678");
    expect(refFor(EV, doc)).toBe("bogdan5678");
    expect(rememberRef(EV, "?ref=<script>", doc)).toBeNull();
    expect(refFor(EV, doc)).toBe("bogdan5678");
    expect(refFor("0e000000-0000-4000-8000-000000000002", doc)).toBe("");
  });
});

const product = (id: string, allIn: number): ShopProduct => ({
  id,
  type: "pass",
  name: { ro: id, en: id },
  perks: [],
  allInMinor: allIn,
  fanFeeMinor: 0,
  sale: { steps: [{ mode: "by_date", fromAt: null, afterSold: null, allInMinor: allIn, fanFeeMinor: 0 }], salesFrom: null, salesUntil: null, maxPerOrder: 6, requires: [], isTicket: true, poolIds: ["p"], choice: "none", days: [], slots: [], firstStart: null, plan: null },
});

describe("discount in the cart", () => {
  it("scenario Discount in the cart: ANA10 on a 539 RON all-in ticket shows 485.10 RON", () => {
    const plus = product("plus", 53900);
    const ev = { id: EV, products: [plus], sale: { version: 3 } } as unknown as ShopEvent;
    const ctx: PickerCtx = { event: ev, availability: null, now: new Date(), prices: { plus: [48510] } };
    expect(unitPrice(plus, ctx)).toBe(48510);
    expect(total([{ productId: "plus", qty: 2, instance: null }], ctx)).toBe(97020);
    const href = checkoutHref("/s/nibiru/ro", ev, [{ productId: "plus", qty: 1, instance: null }], { shop: "vip" });
    const q = new URL(href, "https://x").searchParams;
    expect(q.get("shop")).toBe("vip");
    expect(q.get("code")).toBeNull(); // a code never goes in an address
    expect(q.get("v")).toBe("3");
  });
});
