// Step 10 in the shop's browser: tracked links (?ref=, kept 7 days in a first-party cookie per
// event, the last click wins) and the shape of a checked code. The core decides everything again
// at hold time; these only carry the fan's choice to it.
import type { ShopEvent, ShopProduct } from "./catalogue";
import { saleProduct } from "./shop-view";
import type { PublicSnapshot } from "./published";

export const REF_DAYS = 7;
const REF = /^[a-z0-9]{8,24}$/;
const cookieName = (eventId: string) => `eps_ref_${eventId.replace(/-/g, "").slice(0, 32)}`;

/** Reads ?ref= from the address and keeps it for the event (overwriting an older one: last click wins). */
export function rememberRef(eventId: string, search: string, doc: Pick<Document, "cookie"> = document): string | null {
  const ref = new URLSearchParams(search).get("ref")?.trim().toLowerCase() ?? "";
  if (!REF.test(ref)) return null;
  doc.cookie = `${cookieName(eventId)}=${ref}; Max-Age=${REF_DAYS * 86400}; Path=/; SameSite=Lax${typeof location !== "undefined" && location.protocol === "https:" ? "; Secure" : ""}`;
  return ref;
}

/** The kept ref of an event, or "". */
export function refFor(eventId: string, doc: Pick<Document, "cookie"> = document): string {
  const name = cookieName(eventId) + "=";
  for (const part of doc.cookie.split(";")) {
    const p = part.trim();
    if (p.startsWith(name)) {
      const v = p.slice(name.length);
      return REF.test(v) ? v : "";
    }
  }
  return "";
}

export type CodeCheck = {
  code: string;
  kind: "discount" | "access";
  percentBps?: number;
  amountMinor?: number;
  shop?: string;
  /** The discounted all-in price per unit, per product and price step. */
  prices: Record<string, number[]>;
  unlocked: PublicSnapshot["products"];
  promoter: boolean;
};

/** A hidden product an access code unlocked, as the picker shows it (its public terms only). */
export function unlockedProduct(ev: ShopEvent, p: PublicSnapshot["products"][number]): ShopProduct | null {
  if (!ev.sale || !p.priceSteps.length) return null;
  const pools = ev.sale.pools.map((x) => ({ poolId: x.poolId, name: "", scope: x.scope, instances: [] }));
  const snap = { pools, event: { days: ev.days } } as unknown as PublicSnapshot;
  const visible = new Set(ev.products.map((x) => x.id));
  const sale = saleProduct(snap, p, visible);
  return { id: p.productId, type: p.type, name: p.name, perks: p.perks, allInMinor: p.priceSteps[0].allInMinor, fanFeeMinor: p.priceSteps[0].fanFeeMinor, sale };
}

/** The code a fan applied for an event, handed to the checkout in this tab only (never in an address). */
const codeKey = (eventId: string) => `eps-code:${eventId}`;

export function handCode(eventId: string, code: string | null) {
  try {
    if (code) sessionStorage.setItem(codeKey(eventId), code);
    else sessionStorage.removeItem(codeKey(eventId));
  } catch {}
}

export function handedCode(eventId: string): string {
  try {
    const v = sessionStorage.getItem(codeKey(eventId)) ?? "";
    return /^[A-Za-z0-9_-]{1,40}$/.test(v) ? v : "";
  } catch {
    return "";
  }
}
