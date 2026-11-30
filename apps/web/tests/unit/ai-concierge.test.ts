// Spec ai-concierge (step 11): a fan's request to a suggested cart of the page's published products,
// priced from the snapshot, capped by the picker's rules, never what the shop cannot sell now.
import { describe, expect, it } from "vitest";
import { checkCart, offerable, runConcierge } from "@/lib/ai/concierge";
import { FakeModelClient, lastToolResults } from "@/lib/ai/model-client";
import { DemoModelClient } from "@/lib/ai/demo-model";
import { shopEventFromSnapshot } from "@/lib/storefront/shop-view";
import type { Availability, AvailabilityState } from "@/lib/storefront/picker";
import type { SaleSnapshot } from "@/lib/snapshot/types";
import { galaxiaSnapshot, GA, CAMPING } from "./snapshot-fixture";

const NOW = new Date("2026-12-05T10:00:00Z");
const VIP = "0d000000-0000-4000-8000-0000000000a1";
const HIDDEN = "0d000000-0000-4000-8000-0000000000a2";
const LOTTERY = "0d000000-0000-4000-8000-0000000000a3";

/** Galaxia plus a VIP pass, a hidden product and a lottery-held one. */
function snapshot(): SaleSnapshot {
  const s = galaxiaSnapshot();
  const ga = s.products.find((p) => p.productId === GA)!;
  const clone = (id: string, en: string, allIn: number, visible = true) => ({
    ...structuredClone(ga),
    productId: id,
    name: { ro: en, en },
    visible,
    priceSteps: [{ ...ga.priceSteps[0], allInMinor: allIn, faceMinor: allIn - 1000 }],
  });
  s.products.push(clone(VIP, "VIP pass", 120000), clone(HIDDEN, "Crew pass", 1000, false), clone(LOTTERY, "Lottery pass", 30000));
  return s;
}

function availability(s: SaleSnapshot, over: Record<string, Partial<Availability>> = {}): AvailabilityState {
  return {
    products: Object.fromEntries(s.products.map((p) => [p.productId, { status: "on_sale" as const, allInMinor: p.priceSteps[0].allInMinor, priceStepIndex: 0, ...(over[p.productId] ?? {}) }])),
    instances: {},
  };
}

const suggest = (items: { product_id: string; quantity: number; day?: string | null }[], extra: Partial<{ party_size: number | null; budget_per_person_minor: number | null; note: string }> = {}) => ({
  items: items.map((i) => ({ day: null, ...i })),
  party_size: null,
  budget_per_person_minor: null,
  note: "",
  ...extra,
});

describe("concierge", () => {
  it("weekend for four: a cart of existing products with all-in prices from the snapshot and a total", async () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const a = availability(s, { [LOTTERY]: { lotteryId: "0f000000-0000-4000-8000-000000000001" } });
    const client = new FakeModelClient([
      { toolCalls: [{ name: "search_products", input: { query: null, max_price_minor: 30000, day: null } }] },
      // The model also writes a (wrong) price into its note; the cart never uses it.
      { toolCalls: [{ name: "suggest_cart", input: suggest([{ product_id: GA, quantity: 4 }, { product_id: CAMPING, quantity: 1 }], { party_size: 4, budget_per_person_minor: 30000, note: "4 × GA at 100 RON" }) }] },
    ]);
    const r = await runConcierge({ client, message: "weekend for 4, hip-hop, 300 RON each", locale: "en", event: ev, availability: a, now: NOW });
    expect(r.status).toBe("suggested");
    if (r.status !== "suggested") return;
    const s1 = r.suggestion;
    expect(s1.items.map((i) => [i.productId, i.qty, i.unitMinor])).toEqual([
      [GA, 4, 55248],
      [CAMPING, 1, 20398],
    ]);
    expect(s1.totalMinor).toBe(4 * 55248 + 20398);
    expect(s1.perPersonMinor).toBe(Math.ceil((4 * 55248 + 20398) / 4));
    // Over the 300 RON budget: said, with the closest option shown.
    expect(s1.overBudget).toBe(true);
    // The search the model saw: only products the shop sells now, within its price filter (the hidden
    // product and the lottery-held one at 300 RON are never listed).
    const listed = JSON.parse(lastToolResults(client.requests[1])[0].text).products.map((p: { product_id: string }) => p.product_id);
    expect(listed).toEqual([CAMPING]);
  });

  it("product not in the shop, or above the per-account cap: dropped or capped, and the fan is told why", () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const out = checkCart(suggest([{ product_id: "0d000000-0000-4000-8000-00000000dead", quantity: 1 }, { product_id: GA, quantity: 9 }]), ev, availability(s), NOW);
    expect(out.dropped.map((d) => d.reason)).toEqual(["not_in_shop", "capped"]);
    // Galaxia: at most 6 per order and 6 per account.
    expect(out.lines).toEqual([{ productId: GA, instance: null, qty: 6 }]);
  });

  it("never suggests what cannot be bought there: hidden, lottery-held, sold out or not yet on sale", () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const a = availability(s, { [LOTTERY]: { lotteryId: "0f000000-0000-4000-8000-000000000001" }, [VIP]: { status: "sold_out" } });
    expect(offerable(ev, a, NOW).map((o) => o.p.id).sort()).toEqual([GA, CAMPING].sort());
    const out = checkCart(suggest([{ product_id: HIDDEN, quantity: 1 }, { product_id: LOTTERY, quantity: 1 }, { product_id: VIP, quantity: 2 }]), ev, a, NOW);
    expect(out.lines).toEqual([]);
    expect(out.dropped.map((d) => d.reason)).toEqual(["not_in_shop", "not_on_sale", "not_on_sale"]);
    const later = availability(s, { [GA]: { status: "not_yet", opensAt: "2027-01-01T10:00:00Z" } });
    expect(offerable(shopEventFromSnapshot(s, null, NOW), later, NOW).map((o) => o.p.id)).not.toContain(GA);
  });

  it("a price below the real one cannot be asked for: every line is priced from the snapshot step in force", () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    // The core says the ladder moved to its second step: that is the price, whatever the fan or model says.
    const a = availability(s, { [GA]: { priceStepIndex: 1, allInMinor: 61398 } });
    const out = checkCart(suggest([{ product_id: GA, quantity: 2 }], { note: "Special price: 50 RON" }), ev, a, NOW);
    expect(out.items[0].unitMinor).toBe(61398);
    expect(out.totalMinor).toBe(2 * 61398);
  });

  it("an add-on without its ticket is taken out", () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const out = checkCart(suggest([{ product_id: CAMPING, quantity: 2 }]), ev, availability(s), NOW);
    expect(out.lines).toEqual([]);
    expect(out.dropped.map((d) => d.reason)).toEqual(["needs_ticket"]);
  });

  it("an unknown tool or a model outage never produces a cart", async () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const unknown = await runConcierge({ client: new FakeModelClient([{ toolCalls: [{ name: "create_hold", input: {} }] }, { text: "done" }]), message: "x", locale: "ro", event: ev, availability: availability(s), now: NOW });
    expect(unknown.status).toBe("no_suggestion");
    const down = await runConcierge({ client: new FakeModelClient([{ fail: "timeout" }]), message: "x", locale: "ro", event: ev, availability: availability(s), now: NOW });
    expect(down.status).toBe("unavailable");
  });

  it("the demo model suggests the cheapest ticket for the party size the fan typed", async () => {
    const s = snapshot();
    const ev = shopEventFromSnapshot(s, null, NOW);
    const a = availability(s, { [LOTTERY]: { lotteryId: "0f000000-0000-4000-8000-000000000001" } });
    const r = await runConcierge({ client: new DemoModelClient(), message: "weekend pentru 3", locale: "ro", event: ev, availability: a, now: NOW });
    expect(r.status).toBe("suggested");
    if (r.status === "suggested") expect(r.suggestion.lines).toEqual([{ productId: GA, instance: null, qty: 3 }]);
  });
});
