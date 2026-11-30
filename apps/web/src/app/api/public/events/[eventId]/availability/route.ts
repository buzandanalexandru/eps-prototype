// GET /api/public/events/<id>/availability: the core's public availability answer, served from our
// own origin (design D3.6) so shop pages need no cross-origin request (CSP connect-src 'self', no
// CORS widening, and it works on brand hostnames). The CDN keeps each answer 2 seconds (and serves
// it a little longer while refreshing or when the core fails), so an on-sale crowd costs about one
// call to the core per event per 2 seconds per edge region. A query string is refused, so nobody
// can bypass the CDN's copy by varying it; failures are cached 5 seconds, a 404 never publicly.
import * as z from "zod";
import { fetchCoreAvailability } from "@/lib/storefront/core-availability";

export const dynamic = "force-dynamic";

/** 503: cached 5 s at the edge so a failing core is not hammered; 400 and 404: never cached publicly. */
const CACHE: Record<number, string> = { 503: "public, max-age=5, s-maxage=5" };

const problem = (status: number, code: string) =>
  Response.json(
    { type: `https://eps.dev/problems/${code}`, title: code, status, code },
    { status, headers: { "Content-Type": "application/problem+json", "Cache-Control": CACHE[status] ?? "no-store" } },
  );

export async function GET(req: Request, { params }: { params: Promise<{ eventId: string }> }) {
  if (new URL(req.url).search) return problem(400, "invalid_request");
  const { eventId } = await params;
  if (!z.uuid().safeParse(eventId).success) return problem(404, "not_found");
  const r = await fetchCoreAvailability(eventId);
  if (r.state !== "ok") return r.state === "missing" ? problem(404, "not_found") : problem(503, "unavailable");
  return Response.json(r.data, {
    headers: { "Cache-Control": "public, max-age=2, s-maxage=2, stale-while-revalidate=10, stale-if-error=60", "X-Content-Type-Options": "nosniff" },
  });
}
