// Signed cart links for AI assistants (step 11, H3; design D7): a token carrying an event, the cart
// items and an expiry 30 minutes ahead, signed with HMAC-SHA256 under a key derived from the
// server's secret. A link creates no hold and no order: opening it only pre-fills the shop's cart.
import { createHmac, timingSafeEqual } from "node:crypto";
import { authSecret } from "../env";
import { parseItems, type Line } from "../storefront/picker";

export const CART_LINK_MINUTES = 30;

const key = () => createHmac("sha256", authSecret()).update("eps:mcp-cart-link:v1").digest();
const sign = (payload: string) => createHmac("sha256", key()).update(payload).digest("base64url");

export function itemsParam(lines: Line[]): string {
  return lines.map((l) => [l.productId, String(l.qty), ...(l.instance ? [l.instance] : [])].join(":")).join(",");
}

export function signCartLink(eventId: string, lines: Line[], now = new Date()): { token: string; expiresAt: Date } {
  const expiresAt = new Date(now.getTime() + CART_LINK_MINUTES * 60_000);
  const payload = Buffer.from(JSON.stringify({ e: eventId, i: itemsParam(lines), x: Math.floor(expiresAt.getTime() / 1000) })).toString("base64url");
  return { token: `${payload}.${sign(payload)}`, expiresAt };
}

export type CartLinkCheck = { ok: true; eventId: string; lines: Line[] } | { ok: false; reason: "expired" | "invalid"; eventId: string | null };

/** Verifies a token; on failure, the event it names when that can be read (to open its shop empty). */
export function verifyCartLink(token: string, now = new Date()): CartLinkCheck {
  const [payload, mac, extra] = token.split(".");
  let claims: { e?: unknown; i?: unknown; x?: unknown } = {};
  try {
    const parsed: unknown = JSON.parse(Buffer.from(payload ?? "", "base64url").toString("utf8"));
    // Only a plain object carries claims (null, arrays and scalars do not).
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return { ok: false, reason: "invalid", eventId: null };
    claims = parsed as typeof claims;
  } catch {
    return { ok: false, reason: "invalid", eventId: null };
  }
  const eventId = typeof claims.e === "string" && /^[0-9a-f-]{36}$/.test(claims.e) ? claims.e : null;
  const good = Buffer.from(sign(payload ?? ""));
  const given = Buffer.from(typeof mac === "string" ? mac : "");
  // Byte lengths, not string lengths: timingSafeEqual throws on buffers of different sizes.
  const macOk = !extra && given.length === good.length && timingSafeEqual(given, good);
  if (!macOk || !eventId || typeof claims.i !== "string" || typeof claims.x !== "number") return { ok: false, reason: "invalid", eventId };
  if (claims.x * 1000 <= now.getTime()) return { ok: false, reason: "expired", eventId };
  const lines = parseItems(claims.i);
  if (!lines) return { ok: false, reason: "invalid", eventId };
  return { ok: true, eventId, lines };
}
