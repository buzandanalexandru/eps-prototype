// GET /api/mcp/cart/<token> (step 11, H3): opens an AI assistant's cart link. A valid, unexpired
// token sends the fan to the organiser's own shop with the items in its cart (#cart=..., read by the
// ticket picker); an expired or altered one opens that shop with an empty cart and a short message.
// Nothing is held: the fan continues to checkout from the shop as usual.
import { getMarketplace, MARKETPLACE_PAGE, type MarketplaceEntry } from "@/lib/growth/marketplace";
import { itemsParam, verifyCartLink } from "@/lib/ai/cart-link";

export const dynamic = "force-dynamic";

async function findListed(eventId: string): Promise<MarketplaceEntry | null> {
  for (let page = 1; page <= 3; page++) {
    const rows = await getMarketplace(page);
    const hit = rows.slice(0, MARKETPLACE_PAGE).find((x) => x.eventId === eventId);
    if (hit) return hit;
    if (rows.length <= MARKETPLACE_PAGE) break;
  }
  return null;
}

export async function GET(req: Request, { params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  const check = verifyCartLink(token.slice(0, 4096));
  const entry = check.eventId ? await findListed(check.eventId) : null;
  const headers = { "Cache-Control": "no-store", "Referrer-Policy": "no-referrer" };
  if (!entry) return new Response("This cart link is not valid.", { status: 404, headers: { ...headers, "Content-Type": "text/plain; charset=utf-8" } });
  const lang = (req.headers.get("accept-language") ?? "").toLowerCase().startsWith("ro") ? "ro" : "en";
  const hash = check.ok ? encodeURIComponent(itemsParam(check.lines)) : "expired";
  const url = new URL(`/s/${entry.brandSlug}/${lang}/e/${entry.snapshot.event.slug}#cart=${hash}`, req.url);
  return new Response(null, { status: 303, headers: { ...headers, Location: url.toString().replace(/^https?:\/\/[^/]+/, "") } });
}
