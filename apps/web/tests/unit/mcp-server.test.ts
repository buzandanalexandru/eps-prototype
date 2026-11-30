// Spec ai-agent-access (step 11): the MCP endpoint's protocol, its three read-only tools over the
// marketplace's published, listed events, availability bands without counts, signed cart links that
// hold nothing, and the per-address rate limit.
import { describe, expect, it } from "vitest";
import { handleMcp, LATEST_VERSION, needsData, type McpDeps } from "@/lib/ai/mcp";
import { signCartLink, verifyCartLink } from "@/lib/ai/cart-link";
import type { MarketplaceEntry } from "@/lib/growth/marketplace";
import type { PublicSnapshot } from "@/lib/storefront/published";
import type { Availability } from "@/lib/storefront/picker";
import { hit } from "@/lib/ai/limits";
import { LIMITS } from "@/lib/ai/config";
import { galaxiaSnapshot, GA, CAMPING } from "./snapshot-fixture";
import { describeDb, tx } from "./db";

const NOW = new Date("2026-12-05T10:00:00Z");
const GALAXIA = "0e000000-0000-4000-8000-000000000001";
const WINTER = "0e000000-0000-4000-8000-0000000000b2";

function entries(): MarketplaceEntry[] {
  const g = galaxiaSnapshot() as unknown as PublicSnapshot;
  const w = galaxiaSnapshot() as unknown as PublicSnapshot;
  w.eventId = WINTER;
  w.isSample = false;
  w.event = { ...w.event, slug: "winter-gala", name: { ro: "Gala de iarnă", en: "Winter gala" }, venue: { name: "Sala Palatului", address: "București", lat: null, lng: null }, days: [{ date: "2027-01-20", opens: "19:00", closes: "23:00" }] };
  return [
    { eventId: GALAXIA, brandSlug: "nibiru", brandName: "NIBIRU", organiserName: "NIBIRU (sample)", isSample: true, snapshot: g },
    { eventId: WINTER, brandSlug: "gala", brandName: "Gala", organiserName: "Gala Events", isSample: false, snapshot: w },
  ];
}

function deps(over: Partial<Record<string, Partial<Availability>>> = {}): McpDeps {
  return {
    events: async () => entries(),
    availability: async (id) => {
      const s = entries().find((e) => e.eventId === id)!.snapshot;
      return { products: Object.fromEntries(s.products.map((p) => [p.productId, { status: "on_sale" as const, allInMinor: p.priceSteps[0].allInMinor, priceStepIndex: 0, ...(over[p.productId] ?? {}) }])), instances: {} };
    },
    origin: "https://eps.example",
    now: NOW,
  };
}

let id = 0;
const rpc = (method: string, params?: unknown) => ({ jsonrpc: "2.0", id: ++id, method, params });
async function call(name: string, args: unknown, d = deps()) {
  const r = await handleMcp(rpc("tools/call", { name, arguments: args }), LATEST_VERSION, d);
  return (r.body as { result: { structuredContent: Record<string, unknown>; isError?: boolean; content: { text: string }[] } }).result;
}

describe("MCP server", () => {
  it("assistant lists the tools: search_events, get_event and create_cart_link with their input schemas", async () => {
    const init = await handleMcp(rpc("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "test", version: "1" } }), null, deps());
    expect(init.body).toMatchObject({ result: { protocolVersion: "2025-06-18", capabilities: { tools: {} }, serverInfo: { name: "eps-events" } } });
    // An unknown version gets the latest one we support.
    const other = await handleMcp(rpc("initialize", { protocolVersion: "1999-01-01" }), null, deps());
    expect((other.body as { result: { protocolVersion: string } }).result.protocolVersion).toBe(LATEST_VERSION);
    expect(await handleMcp({ jsonrpc: "2.0", method: "notifications/initialized" }, LATEST_VERSION, deps())).toEqual({ status: 202 });
    const list = await handleMcp(rpc("tools/list"), LATEST_VERSION, deps());
    const tools = (list.body as { result: { tools: { name: string; inputSchema: { type: string; properties: Record<string, unknown> }; annotations: { readOnlyHint: boolean } }[] } }).result.tools;
    expect(tools.map((t) => t.name)).toEqual(["search_events", "get_event", "create_cart_link"]);
    for (const t of tools) {
      expect(t.inputSchema.type).toBe("object");
      expect(t.annotations.readOnlyHint).toBe(true);
    }
    expect(Object.keys(tools[0].inputSchema.properties)).toEqual(expect.arrayContaining(["city", "date_from", "date_to"]));
  });

  it("answers protocol errors with the JSON-RPC codes", async () => {
    const d = deps();
    expect((await handleMcp(rpc("resources/list"), LATEST_VERSION, d)).body).toMatchObject({ error: { code: -32601 } });
    expect((await handleMcp(rpc("tools/call", { name: "buy_tickets", arguments: {} }), LATEST_VERSION, d)).body).toMatchObject({ error: { code: -32602 } });
    expect((await handleMcp([rpc("ping")], LATEST_VERSION, d)).body).toMatchObject({ error: { code: -32600 } });
    expect(await handleMcp(rpc("ping"), "2020-01-01", d)).toMatchObject({ status: 400 });
    expect((await handleMcp(rpc("ping"), null, d)).body).toMatchObject({ result: {} });
  });

  it("search events by city and dates: only listed events in range, all-in 'from' price, shop URL, sample marked", async () => {
    const r = await call("search_events", { city: "costinești", date_from: "2027-07-01", date_to: "2027-07-31" });
    const events = r.structuredContent.events as { event_id: string; from_price: { amount_minor: number; all_in: boolean }; shop_url: string; sample_data: boolean }[];
    expect(events.map((e) => e.event_id)).toEqual([GALAXIA]);
    expect(events[0].from_price).toMatchObject({ amount_minor: 55248, all_in: true });
    expect(events[0].shop_url).toBe("https://eps.example/s/nibiru/en/e/galaxia-2027");
    expect(events[0].sample_data).toBe(true);
    const winter = await call("search_events", { date_to: "2027-02-01" });
    expect((winter.structuredContent.events as { event_id: string }[]).map((e) => e.event_id)).toEqual([WINTER]);
  });

  it("an unlisted or unpublished event is not found", async () => {
    const r = await call("get_event", { event_id: "0e000000-0000-4000-8000-0000000000ff" });
    expect(r.isError).toBe(true);
    expect(r.structuredContent.error).toBe("event_not_found");
    const link = await call("create_cart_link", { event_id: "0e000000-0000-4000-8000-0000000000ff", items: [{ product_id: GA, quantity: 1 }] });
    expect(link.isError).toBe(true);
  });

  it("availability without stock numbers: available, low or sold out, never a count", async () => {
    const r = await call("get_event", { event_id: GALAXIA }, deps({ [GA]: { remaining: 7 }, [CAMPING]: { status: "sold_out" } }));
    const products = r.structuredContent.products as { product_id: string; availability: string; all_in_price_minor: number }[];
    expect(Object.fromEntries(products.map((p) => [p.product_id, p.availability]))).toEqual({ [GA]: "low", [CAMPING]: "sold_out" });
    expect(products.find((p) => p.product_id === GA)!.all_in_price_minor).toBe(55248);
    const text = r.content[0].text;
    expect(text).not.toMatch(/remaining|capacity|organiserNet|"7"|:7[,}]/);
  });

  it("cart link: signed, 30 minutes, the organiser's shop, items limited like the shop's picker; nothing held", async () => {
    const r = await call("create_cart_link", { event_id: GALAXIA, items: [{ product_id: GA, quantity: 20 }, { product_id: CAMPING, quantity: 2 }] });
    expect(r.isError).toBeUndefined();
    const sc = r.structuredContent as { cart_url: string; expires_at: string; items: { product_id: string; quantity: number }[] };
    expect(new Date(sc.expires_at).getTime() - NOW.getTime()).toBe(30 * 60_000);
    // Galaxia: at most 6 per order (and per account).
    expect(sc.items).toEqual([
      { product_id: GA, quantity: 6, day: null },
      { product_id: CAMPING, quantity: 2, day: null },
    ]);
    const token = sc.cart_url.split("/api/mcp/cart/")[1];
    expect(sc.cart_url.startsWith("https://eps.example/api/mcp/cart/")).toBe(true);
    expect(verifyCartLink(token, NOW)).toMatchObject({ ok: true, eventId: GALAXIA });
  });

  it("expired or altered link: refused, naming the event so its shop opens with an empty cart", () => {
    const { token } = signCartLink(GALAXIA, [{ productId: GA, instance: null, qty: 2 }], NOW);
    expect(verifyCartLink(token, new Date(NOW.getTime() + 31 * 60_000))).toEqual({ ok: false, reason: "expired", eventId: GALAXIA });
    const [payload, mac] = token.split(".");
    const forged = Buffer.from(JSON.stringify({ ...JSON.parse(Buffer.from(payload, "base64url").toString()), i: `${GA}:100` })).toString("base64url");
    expect(verifyCartLink(`${forged}.${mac}`, NOW)).toEqual({ ok: false, reason: "invalid", eventId: GALAXIA });
    expect(verifyCartLink("garbage", NOW)).toMatchObject({ ok: false, reason: "invalid" });
  });
});

describeDb("MCP rate limit", () => {
  it("limits each client address to 60 calls per minute", async () => {
    const bucket = `mcp_ip:test${Date.now()}`;
    const now = new Date("2027-01-10T10:00:30Z");
    for (let i = 0; i < 60; i++) expect((await tx({}, (c) => hit(c, bucket, LIMITS.mcpPerAddress, now))).ok).toBe(true);
    expect(await tx({}, (c) => hit(c, bucket, LIMITS.mcpPerAddress, now))).toEqual({ ok: false, retryAt: new Date("2027-01-10T10:01:00Z") });
  });
});

// The correctness review's reproductions (step 11 review): protocol and cart-link robustness.
describe("MCP review reproductions", () => {
  const empty: McpDeps = { events: async () => [], availability: async () => null, origin: "https://x", now: new Date() };
  for (const name of ["toString", "constructor", "hasOwnProperty"]) {
    it(`tools/call ${name} is an unknown tool (-32602), not a throw`, async () => {
      const r = await handleMcp({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: {} } }, null, empty);
      expect((r.body as { error?: { code: number } }).error?.code).toBe(-32602);
    });
  }
  it("a payload of null does not throw", () => {
    const p = Buffer.from("null").toString("base64url");
    expect(() => verifyCartLink(`${p}.${"x".repeat(43)}`)).not.toThrow();
    expect(verifyCartLink(`${p}.${"x".repeat(43)}`)).toMatchObject({ ok: false, reason: "invalid" });
  });
  it("a non-ASCII mac of the same string length does not throw", () => {
    const t = signCartLink("0e000000-0000-4000-8000-000000000001", [{ productId: "0e000000-0000-4000-8000-000000000002", qty: 1, instance: null }]).token;
    const [p, m] = t.split(".");
    expect(() => verifyCartLink(`${p}.${"é".repeat(m.length)}`)).not.toThrow();
  });
  it("a message without method or id is an invalid request", async () => {
    const r = await handleMcp({ jsonrpc: "2.0" }, null, empty);
    expect(r.status).toBe(200);
    expect(r.body).toMatchObject({ error: { code: -32600 } });
  });
  it("a tool that fails inside answers -32603", async () => {
    const broken: McpDeps = { ...empty, events: async () => { throw new Error("db down"); } };
    const r = await handleMcp({ jsonrpc: "2.0", id: 9, method: "tools/call", params: { name: "search_events", arguments: {} } }, null, broken);
    expect(r.body).toMatchObject({ id: 9, error: { code: -32603 } });
  });
  it("initialize, ping and tools/list never read data", async () => {
    const noData: McpDeps = { ...empty, events: async () => { throw new Error("must not be called"); }, availability: async () => { throw new Error("must not be called"); } };
    for (const method of ["initialize", "ping", "tools/list"]) expect((await handleMcp({ jsonrpc: "2.0", id: 1, method }, null, noData)).body).toHaveProperty("result");
    expect(needsData({ jsonrpc: "2.0", id: 1, method: "tools/list" })).toBe(false);
    expect(needsData({ jsonrpc: "2.0", id: 1, method: "tools/call" })).toBe(true);
  });
});

