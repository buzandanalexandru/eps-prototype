// Recorded-style copilot answers for the tests (step 11, design D2): tool inputs as the model would
// send them, for a valid draft, a Romanian brief, a broken pool link, a low-contrast theme and
// out-of-range values. Built from the demo draft so dates stay in the future.
import { demoDraft } from "@/lib/ai/demo-model";
import type { ScriptedTurn } from "@/lib/ai/model-client";

export type Draft = ReturnType<typeof demoDraft>;

export const draft = (today: string): Draft => structuredClone(demoDraft(today));

export const calls = (d: Draft): ScriptedTurn => ({
  toolCalls: [
    { name: "propose_event", input: d.event },
    { name: "propose_products", input: d.products },
    { name: "propose_storefront", input: d.storefront },
  ],
});

/** A Romanian brief's draft, with the legacy cedilla letters the platform must correct (ş, ţ). */
export function romanian(today: string): Draft {
  const d = draft(today);
  d.event.name = { ro: "Festivalul Mării de la Costineşti", en: "Costinești Sea Festival" };
  d.event.description = { ro: "Trei zile de muzică pe plajă, cu scene în aer liber şi camping.", en: "Three days of music on the beach, with open-air stages and camping." };
  d.products.products[0].name = { ro: "Abonament general (toate zilele)", en: "General pass (all days)" };
  d.storefront.tagline = { ro: "Vara începe la ţărm.", en: "Summer starts at the shore." };
  return d;
}

/** A product pointing at a pool that does not exist. */
export function missingPool(today: string): Draft {
  const d = draft(today);
  d.products.products[1].pool_keys = ["vip-area"];
  return d;
}

/** Light text on a light page: fails the brand kit's contrast check. */
export function lowContrast(today: string): Draft {
  const d = draft(today);
  d.storefront.mode = "light";
  d.storefront.light = { ...d.storefront.light, onSurface: "#d4d4d8", muted: "#e4e4e7" };
  return d;
}

/** What a brief asking for invalid values produces: a negative price, 1 million capacity, a font that does not exist. */
export function outOfRange(today: string): Draft {
  const d = draft(today);
  d.products.products[0].ladder.steps[0].price_minor = -100;
  d.products.pools[0].capacity = 1_000_000;
  (d.storefront as Record<string, unknown>).font_heading = "comic_sans";
  return d;
}
