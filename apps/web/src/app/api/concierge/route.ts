// POST /api/concierge (step 11, H2 Thin): a fan's request on a published event page to a suggested
// cart. Public (no sign-in), same-origin only. Reads only the published shop (live storefront and the
// public snapshots: no drafts, hidden products or organiser amounts) and the core's availability;
// limited per address and per organiser, within the daily AI budget; nothing is stored and nothing
// is held: the fan adds the suggestion to the normal cart.
import * as z from "zod";
import { getAppPool } from "@/lib/db/pool";
import { withTx } from "@/lib/db/tx";
import { sameOrigin } from "@/lib/storefront/access";
import { readAnswer } from "@/lib/storefront/availability-answer";
import { fetchCoreAvailability } from "@/lib/storefront/core-availability";
import { getPublishedShop } from "@/lib/storefront/shop-data";
import { shopEventFromSnapshot } from "@/lib/storefront/shop-view";
import { LIMITS, MAX_FAN_MESSAGE, costMicros } from "@/lib/ai/config";
import { newModelClient } from "@/lib/ai/client";
import { runConcierge } from "@/lib/ai/concierge";
import { addressKey, budgetOpen, clientAddress, hit, spend } from "@/lib/ai/limits";
import { logAi } from "@/lib/ai/metrics";

export const dynamic = "force-dynamic";
export const maxDuration = 60;

const body = z.object({
  brand: z.string().regex(/^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/),
  locale: z.enum(["ro", "en"]),
  eventId: z.uuid(),
  message: z.string().trim().min(1).max(MAX_FAN_MESSAGE),
});
const headers = { "Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff" };
const json = (status: number, b: Record<string, unknown>) => Response.json(b, { status, headers });

export async function POST(req: Request) {
  if (!sameOrigin(req)) return json(403, { code: "forbidden" });
  const started = Date.now();
  const raw = await req.json().catch(() => null);
  const p = body.safeParse(raw);
  if (!p.success) {
    const long = typeof (raw as { message?: unknown })?.message === "string" && (raw as { message: string }).message.trim().length > MAX_FAN_MESSAGE;
    return json(422, { code: long ? "message_too_long" : "invalid" });
  }
  const shop = await getPublishedShop({ slug: p.data.brand });
  const snap = shop?.snapshots[p.data.eventId];
  if (!shop || !snap) return json(404, { code: "not_found" });

  try {
    const refused = await withTx(getAppPool(), {}, async (c) => {
      const a = await hit(c, `concierge_ip:${addressKey(clientAddress(req.headers))}`, LIMITS.conciergePerAddress);
      if (!a.ok) return { code: "rate_limited", retryAt: a.retryAt };
      const o = await hit(c, `concierge_org:${shop.organiserId}`, LIMITS.conciergePerOrganiser);
      if (!o.ok) return { code: "rate_limited", retryAt: o.retryAt };
      const b = await budgetOpen(c, "concierge", shop.organiserId);
      if (!b.ok) return { code: "budget", retryAt: b.retryAt };
      return null;
    });
    if (refused) {
      logAi({ feature: "concierge", outcome: refused.code, latencyMs: Date.now() - started });
      return json(429, { code: refused.code, retryAt: refused.retryAt.toISOString() });
    }
  } catch (err) {
    console.error("concierge limits failed", (err as Error)?.message);
    return json(503, { code: "unavailable" });
  }

  // What can be bought now, from the core (fails closed: no suggestion without it).
  const now = new Date();
  const ev = shopEventFromSnapshot(snap, null, now);
  const av = await fetchCoreAvailability(ev.id);
  const load = av.state === "ok" ? readAnswer(av.data, ev.sale?.version ?? 0) : { state: "failed" as const };
  if (load.state !== "ok" || load.data.degraded) {
    logAi({ feature: "concierge", outcome: "availability_unknown", latencyMs: Date.now() - started });
    return json(503, { code: "availability_unknown" });
  }

  const client = newModelClient();
  const demo = client.kind !== "claude";
  const r = await runConcierge({ client, message: p.data.message, locale: p.data.locale, event: ev, availability: load.data, now });
  const cost = demo ? 0 : costMicros(r.model, r.usage);
  await withTx(getAppPool(), {}, (c) => spend(c, "concierge", shop.organiserId, cost)).catch((err) => console.error("concierge spend failed", (err as Error)?.message));
  logAi({
    feature: "concierge",
    outcome: r.status,
    model: r.model,
    demo,
    usage: r.usage,
    costMicros: cost,
    latencyMs: Date.now() - started,
    detail: r.status === "suggested" ? { items: r.suggestion.items.length, dropped: r.suggestion.dropped.length } : undefined,
  });
  if (r.status !== "suggested") return json(200, { status: r.status, demo });
  return json(200, { status: "suggested", demo, suggestion: r.suggestion });
}
