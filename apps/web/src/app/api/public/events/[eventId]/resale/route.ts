// GET /api/public/events/<id>/resale: the event's face-value resale tickets on offer now (step 9),
// from the core's public answer, served from our own origin like availability (no personal data:
// listing id, product, day, price and face value). The CDN keeps each answer 2 seconds; a query
// string is refused so nobody bypasses its copy.
import * as z from "zod";
import { coreBaseUrl } from "@/lib/core/url";

export const dynamic = "force-dynamic";

const answer = z.object({
  eventId: z.uuid(),
  version: z.int().min(0),
  currency: z.string().max(3),
  listings: z
    .array(
      z.object({
        id: z.uuid(),
        productId: z.uuid(),
        instance: z.string().regex(/^[0-9a-f-]{36}(@\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?)?$/).optional(),
        priceMinor: z.int().min(1),
        faceMinor: z.int().min(1),
      }),
    )
    .max(200),
});

const problem = (status: number, code: string) =>
  Response.json(
    { type: `https://eps.dev/problems/${code}`, title: code, status, code },
    { status, headers: { "Content-Type": "application/problem+json", "Cache-Control": status === 503 ? "public, max-age=5, s-maxage=5" : "no-store" } },
  );

export async function GET(req: Request, { params }: { params: Promise<{ eventId: string }> }) {
  if (new URL(req.url).search) return problem(400, "invalid_request");
  const { eventId } = await params;
  if (!z.uuid().safeParse(eventId).success) return problem(404, "not_found");
  const base = coreBaseUrl();
  if (!base) return problem(503, "unavailable");
  let res: Response;
  try {
    res = await fetch(`${base}/v1/public/events/${eventId}/resale`, { cache: "no-store", signal: AbortSignal.timeout(3000), headers: { accept: "application/json" } });
  } catch {
    return problem(503, "unavailable");
  }
  if (!res.ok) return problem(503, "unavailable");
  const parsed = answer.safeParse(await res.json().catch(() => null));
  if (!parsed.success || parsed.data.eventId !== eventId) return problem(503, "unavailable");
  return Response.json(parsed.data, {
    headers: { "Cache-Control": "public, max-age=2, s-maxage=2, stale-while-revalidate=10", "X-Content-Type-Options": "nosniff" },
  });
}
