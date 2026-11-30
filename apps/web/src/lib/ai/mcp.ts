// The MCP server for AI assistants (step 11, H3 Thin; design D7), written by hand (no MCP SDK): JSON-RPC
// 2.0 over the Streamable HTTP transport, stateless, answering each POST with one JSON response (no
// SSE stream: every tool is a quick read). It implements initialize with protocol version
// negotiation, ping, tools/list and tools/call, accepts notifications and responses with 202, and
// answers errors with the JSON-RPC codes the specification names.
//
// Public and read-only. The only data is the marketplace's: published events of organisers listed
// on the marketplace, their visible products and all-in prices (control.marketplace_events: no
// drafts, no hidden products, no organiser amounts, no personal data). Availability is a band
// (available, low, sold out, not on sale), never a count. Cart links point to the organiser's own
// shop and create no hold or order.
import * as z from "zod";
import type { MarketplaceEntry } from "../growth/marketplace";
import type { ShopEvent } from "../storefront/catalogue";
import { fromPriceAt, priceAt } from "../storefront/sale-view";
import { normaliseSelection, statusOf, type AvailabilityState, type PickerCtx } from "../storefront/picker";
import { shopEventFromSnapshot } from "../storefront/shop-view";
import { formatMoney, type Currency } from "../pricing/money";
import { CART_LINK_MINUTES, signCartLink } from "./cart-link";

export const SUPPORTED_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26"] as const;
export const LATEST_VERSION = SUPPORTED_VERSIONS[0];
export const SERVER_INFO = { name: "eps-events", title: "EPS events", version: "1.0.0" };

export type McpDeps = {
  /** Listed, published events (bounded). */
  events: () => Promise<MarketplaceEntry[]>;
  /** The core's availability for an event, or null when it cannot be read. */
  availability: (eventId: string) => Promise<AvailabilityState | null>;
  origin: string;
  now: Date;
};

type Rpc = { jsonrpc: "2.0"; id?: string | number | null; method?: string; params?: unknown; result?: unknown; error?: unknown };
export type McpReply = { status: number; body?: unknown };

const err = (id: Rpc["id"], code: number, message: string): McpReply => ({ status: 200, body: { jsonrpc: "2.0", id: id ?? null, error: { code, message } } });
const ok = (id: Rpc["id"], result: unknown): McpReply => ({ status: 200, body: { jsonrpc: "2.0", id, result } });

const date = z.string().regex(/^\d{4}-\d{2}-\d{2}$/);
const uuid = z.uuid();
const inputs = {
  search_events: z.strictObject({
    query: z.string().max(100).optional().describe("Words to match in the event name, venue, city, artists or organiser"),
    city: z.string().max(60).optional(),
    date_from: date.optional().describe("YYYY-MM-DD"),
    date_to: date.optional().describe("YYYY-MM-DD"),
    max_price_minor: z.int().min(0).optional().describe("Highest all-in 'from' price in minor units (29900 = 299.00)"),
    language: z.enum(["ro", "en"]).optional(),
  }),
  get_event: z.strictObject({ event_id: uuid, language: z.enum(["ro", "en"]).optional() }),
  create_cart_link: z.strictObject({
    event_id: uuid,
    items: z.array(z.strictObject({ product_id: uuid, quantity: z.int().min(1).max(20), day: date.optional().describe("For day tickets: the day") })).min(1).max(10),
  }),
};

export const MCP_TOOLS = [
  {
    name: "search_events",
    title: "Search events",
    description: "Find published events sold on EPS by words, city, dates or price. Returns up to 20 events with their all-in 'from' price and the organiser's shop link.",
    inputSchema: z.toJSONSchema(inputs.search_events),
    annotations: { readOnlyHint: true, openWorldHint: false },
  },
  {
    name: "get_event",
    title: "Event details",
    description: "Details of one event: dates, venue, line-up and its tickets with all-in prices and availability (available, low, sold out, not on sale).",
    inputSchema: z.toJSONSchema(inputs.get_event),
    annotations: { readOnlyHint: true, openWorldHint: false },
  },
  {
    name: "create_cart_link",
    title: "Cart link",
    description: `A link to the organiser's own shop with these tickets in the cart, valid ${CART_LINK_MINUTES} minutes. Nothing is reserved or bought: the fan checks and pays in the shop.`,
    inputSchema: z.toJSONSchema(inputs.create_cart_link),
    annotations: { readOnlyHint: true, openWorldHint: false },
  },
];

const nameOf = (n: { ro: string; en: string }, l: "ro" | "en") => n[l] || n.ro || n.en;
const shopUrl = (deps: McpDeps, e: MarketplaceEntry, lang: "ro" | "en") => `${deps.origin}/s/${e.brandSlug}/${lang}/e/${e.snapshot.event.slug}`;
const fmt = (m: number, c: string, l: "ro" | "en") => formatMoney(m, c as Currency, l === "ro" ? "ro-RO" : "en-GB");

function eventView(e: MarketplaceEntry, now: Date): ShopEvent {
  return shopEventFromSnapshot(e.snapshot, null, now);
}

function band(p: ShopEvent["products"][number], ctx: PickerCtx): "available" | "low" | "sold_out" | "not_on_sale" | "unknown" {
  if (!ctx.availability) return "unknown";
  const a = ctx.availability.products[p.id];
  if (a?.lotteryId) return "not_on_sale";
  const st = statusOf(p, ctx);
  if (st === "sold_out") return "sold_out";
  if (st !== "on_sale") return "not_on_sale";
  return typeof a?.remaining === "number" ? "low" : "available";
}

function textResult(data: unknown, isError = false) {
  return { content: [{ type: "text", text: JSON.stringify(data) }], structuredContent: data, ...(isError ? { isError: true } : {}) };
}

async function callTool(name: string, args: unknown, deps: McpDeps): Promise<unknown> {
  const schema = inputs[name as keyof typeof inputs];
  const parsed = schema.safeParse(args ?? {});
  if (!parsed.success) return textResult({ error: "invalid_arguments", issues: parsed.error.issues.slice(0, 5).map((i) => `${i.path.join(".")}: ${i.message}`) }, true);
  const events = await deps.events();
  if (name === "search_events") {
    const a = parsed.data as z.infer<typeof inputs.search_events>;
    const lang = a.language ?? "en";
    const q = a.query?.toLowerCase().trim();
    const city = a.city?.toLowerCase().trim();
    const out = [];
    for (const e of events) {
      const s = e.snapshot;
      const first = s.event.days[0]?.date ?? s.event.startsAt.slice(0, 10);
      const last = s.event.days.at(-1)?.date ?? s.event.endsAt.slice(0, 10);
      if (a.date_from && last < a.date_from) continue;
      if (a.date_to && first > a.date_to) continue;
      const venue = s.event.venue ? `${s.event.venue.name} ${s.event.venue.address}` : "";
      if (city && !venue.toLowerCase().includes(city)) continue;
      const hay = `${s.event.name.ro} ${s.event.name.en} ${venue} ${e.brandName} ${e.organiserName} ${s.event.lineup.map((x) => x.artist).join(" ")}`.toLowerCase();
      if (q && !q.split(/\s+/).every((w) => hay.includes(w))) continue;
      const from = fromPriceAt(eventView(e, deps.now), deps.now, null);
      if (a.max_price_minor !== undefined && (!from || from.allInMinor > a.max_price_minor)) continue;
      out.push({
        event_id: e.eventId,
        name: nameOf(s.event.name, lang),
        first_day: first,
        last_day: last,
        venue: s.event.venue ? { name: s.event.venue.name, address: s.event.venue.address } : null,
        organiser: e.organiserName,
        from_price: from ? { amount_minor: from.allInMinor, currency: s.currency, text: fmt(from.allInMinor, s.currency, lang), all_in: true } : null,
        shop_url: shopUrl(deps, e, lang),
        sample_data: e.isSample,
      });
      if (out.length >= 20) break;
    }
    return textResult({ events: out, note: "Prices are all-in (every fee included). Events marked sample_data are sample data, not real events." });
  }
  const a = parsed.data as { event_id: string; language?: "ro" | "en" };
  const e = events.find((x) => x.eventId === a.event_id);
  if (!e) return textResult({ error: "event_not_found", message: "No published, listed event has this id." }, true);
  const ev = eventView(e, deps.now);
  const availability = await deps.availability(e.eventId);
  const ctx: PickerCtx = { event: ev, availability: availability && availability.degraded !== true ? availability : null, now: deps.now };
  if (name === "get_event") {
    const lang = a.language ?? "en";
    const s = e.snapshot;
    return textResult({
      event_id: e.eventId,
      name: nameOf(s.event.name, lang),
      description: nameOf(s.event.description, lang),
      days: s.event.days,
      timezone: s.timezone,
      venue: s.event.venue ? { name: s.event.venue.name, address: s.event.venue.address } : null,
      lineup: s.event.lineup.map((x) => ({ day: x.date, artist: x.artist, stage: x.stage, starts: x.starts })).slice(0, 100),
      organiser: e.organiserName,
      currency: s.currency,
      products: ev.products.map((p) => {
        const price = priceAt(p, deps.now, ctx.availability?.products[p.id]).allInMinor;
        return {
          product_id: p.id,
          type: p.type,
          name: nameOf(p.name, lang),
          perks: p.perks.map((x) => nameOf(x, lang)),
          all_in_price_minor: price,
          all_in_price_text: fmt(price, s.currency, lang),
          availability: band(p, ctx),
          days: p.sale?.choice === "day" ? p.sale.days : [],
          needs_time_choice: p.sale?.choice === "slot",
          max_per_order: p.sale?.maxPerOrder ?? 0,
        };
      }),
      shop_url: shopUrl(deps, e, lang),
      sample_data: e.isSample,
    });
  }
  // create_cart_link: only the event's visible products, each instance valid, every limit applied.
  const c = parsed.data as z.infer<typeof inputs.create_cart_link>;
  const lines = normaliseSelection(
    ev,
    c.items.map((it) => ({ productId: it.product_id, qty: it.quantity, instance: it.day ?? null })),
  );
  if (!lines.length) return textResult({ error: "no_valid_items", message: "None of these items can be put in this event's cart (unknown product, or a day ticket without a valid day)." }, true);
  const { token, expiresAt } = signCartLink(e.eventId, lines, deps.now);
  return textResult({
    cart_url: `${deps.origin}/api/mcp/cart/${token}`,
    expires_at: expiresAt.toISOString(),
    items: lines.map((l) => ({ product_id: l.productId, quantity: l.qty, day: l.instance })),
    note: "Opens the organiser's own shop with these items in the cart. Nothing is reserved or bought until the fan checks out there; prices, limits and availability are checked again in the shop.",
    sample_data: e.isSample,
  });
}

/** Whether a message needs the database (tool calls only; initialize, ping and tools/list never do). */
export function needsData(message: unknown): boolean {
  return !!message && typeof message === "object" && !Array.isArray(message) && (message as Rpc).method === "tools/call";
}

/** One JSON-RPC message (the POST body) to the HTTP reply. */
export async function handleMcp(message: unknown, protocolHeader: string | null, deps: McpDeps): Promise<McpReply> {
  if (Array.isArray(message)) return err(null, -32600, "Batches are not supported");
  if (!message || typeof message !== "object" || (message as Rpc).jsonrpc !== "2.0") return err(null, -32600, "Invalid Request");
  const m = message as Rpc;
  // A notification (a method, no id) or a response from the client (an id with a result or an
  // error): accepted, nothing to answer. Anything else without a method is not a request.
  if (m.method === undefined) return m.id !== undefined && ("result" in m || "error" in m) ? { status: 202 } : err(null, -32600, "Invalid Request");
  if (typeof m.method !== "string") return err(null, -32600, "Invalid Request");
  if (m.id === undefined) return { status: 202 };
  if (typeof m.id !== "string" && typeof m.id !== "number") return err(null, -32600, "Invalid Request");
  if (m.method !== "initialize" && protocolHeader && !(SUPPORTED_VERSIONS as readonly string[]).includes(protocolHeader)) {
    return { status: 400, body: { jsonrpc: "2.0", id: m.id, error: { code: -32600, message: `Unsupported protocol version: ${protocolHeader}` } } };
  }
  switch (m.method) {
    case "initialize": {
      const asked = (m.params as { protocolVersion?: unknown } | undefined)?.protocolVersion;
      const version = typeof asked === "string" && (SUPPORTED_VERSIONS as readonly string[]).includes(asked) ? asked : LATEST_VERSION;
      return ok(m.id, {
        protocolVersion: version,
        capabilities: { tools: { listChanged: false } },
        serverInfo: SERVER_INFO,
        instructions:
          "Find events sold on EPS and hand the fan a link to the organiser's own shop. Read-only: you cannot reserve, buy or pay. Prices are all-in. Events marked sample_data are sample data.",
      });
    }
    case "ping":
      return ok(m.id, {});
    case "tools/list":
      return ok(m.id, { tools: MCP_TOOLS });
    case "tools/call": {
      const p = m.params as { name?: unknown; arguments?: unknown } | undefined;
      if (!p || typeof p.name !== "string" || !Object.hasOwn(inputs, p.name)) return err(m.id, -32602, `Unknown tool: ${typeof p?.name === "string" ? p.name.slice(0, 60) : ""}`);
      try {
        return ok(m.id, await callTool(p.name, p.arguments, deps));
      } catch (e) {
        console.error("mcp tool failed", (e as Error)?.name, String((e as Error)?.message ?? "").slice(0, 160));
        return err(m.id, -32603, "Internal error");
      }
    }
    default:
      return err(m.id, -32601, "Method not found");
  }
}
