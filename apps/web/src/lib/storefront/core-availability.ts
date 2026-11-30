// The core's public availability answer (design D3.6), shared by the public availability route and
// the step 11 concierge and MCP tools: fetched from the core with a 3 s timeout and validated.
import * as z from "zod";
import { coreBaseUrl } from "../core/url";

export const answer = z.object({
  eventId: z.uuid(),
  version: z.int().min(1),
  generatedAt: z.string().max(40),
  products: z
    .array(
      z.object({
        productId: z.uuid(),
        status: z.enum(["on_sale", "not_yet", "ended", "sold_out"]),
        opensAt: z.string().max(40).optional(),
        priceStepIndex: z.int().min(0).max(100),
        allInMinor: z.int().min(0),
        remaining: z.int().min(0).optional(),
        allHeld: z.boolean().optional(),
        lotteryId: z.uuid().optional(),
      }),
    )
    .max(500),
  instances: z
    .array(z.object({ instanceId: z.string().regex(/^[0-9a-f-]{36}(@\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?)?$/), status: z.enum(["on_sale", "sold_out"]), remaining: z.int().min(0), allHeld: z.boolean().optional() }))
    .max(20_000)
    .default([]),
  // Step 6: a current sale is in degraded mode (the page shows the busy message).
  degraded: z.boolean().optional(),
});

export type CoreAvailability = z.infer<typeof answer>;

/** The answer for an event: "missing" (the core has no live sale), "failed" (unreachable or invalid), or the data. */
export async function fetchCoreAvailability(eventId: string): Promise<{ state: "ok"; data: CoreAvailability } | { state: "missing" | "failed" }> {
  if (!z.uuid().safeParse(eventId).success) return { state: "missing" };
  const base = coreBaseUrl();
  if (!base) return { state: "failed" };
  let res: Response;
  try {
    res = await fetch(`${base}/v1/public/events/${eventId}/availability`, { cache: "no-store", signal: AbortSignal.timeout(3000), headers: { accept: "application/json" } });
  } catch {
    return { state: "failed" };
  }
  if (res.status === 404) return { state: "missing" };
  if (!res.ok) return { state: "failed" };
  const parsed = answer.safeParse(await res.json().catch(() => null));
  if (!parsed.success || parsed.data.eventId !== eventId) return { state: "failed" };
  return { state: "ok", data: parsed.data };
}
