// POST /api/mcp (step 11, H3 Thin): the public, read-only MCP endpoint for AI assistants (Streamable
// HTTP, stateless, JSON responses). Limited to 60 calls per minute per client address; no cookies,
// no sign-in, no personal data in or out. GET (an SSE stream) is not offered: 405.
import { getAppPool } from "@/lib/db/pool";
import { withTx } from "@/lib/db/tx";
import { webOrigin } from "@/lib/env";
import { getMarketplace, MARKETPLACE_PAGE, type MarketplaceEntry } from "@/lib/growth/marketplace";
import { readAnswer } from "@/lib/storefront/availability-answer";
import { fetchCoreAvailability } from "@/lib/storefront/core-availability";
import { LIMITS } from "@/lib/ai/config";
import { addressKey, clientAddress, hit } from "@/lib/ai/limits";
import { handleMcp, needsData } from "@/lib/ai/mcp";
import { logAi } from "@/lib/ai/metrics";

export const dynamic = "force-dynamic";

const MAX_BODY = 64 * 1024;
const MAX_PAGES = 3;
const headers = { "Cache-Control": "no-store", "X-Content-Type-Options": "nosniff" };
const rpcError = (status: number, code: number, message: string, extra: Record<string, string> = {}) =>
  Response.json({ jsonrpc: "2.0", id: null, error: { code, message } }, { status, headers: { ...headers, ...extra } });

async function listedEvents(): Promise<MarketplaceEntry[]> {
  const out: MarketplaceEntry[] = [];
  for (let page = 1; page <= MAX_PAGES; page++) {
    const rows = await getMarketplace(page);
    out.push(...rows.slice(0, MARKETPLACE_PAGE));
    if (rows.length <= MARKETPLACE_PAGE) break;
  }
  return out;
}

export async function POST(req: Request) {
  const started = Date.now();
  const length = Number(req.headers.get("content-length") ?? "0");
  if (length > MAX_BODY) return rpcError(413, -32600, "Request too large");
  if (!(req.headers.get("content-type") ?? "").toLowerCase().includes("application/json")) return rpcError(415, -32700, "Content-Type must be application/json");
  const text = await req.text();
  if (text.length > MAX_BODY) return rpcError(413, -32600, "Request too large");
  let message: unknown;
  try {
    message = JSON.parse(text);
  } catch {
    return rpcError(400, -32700, "Parse error");
  }
  // Only tool calls read data, so only they are counted (initialize, ping and tools/list never touch the database).
  if (needsData(message)) {
    try {
      const r = await withTx(getAppPool(), {}, (c) => hit(c, `mcp_ip:${addressKey(clientAddress(req.headers))}`, LIMITS.mcpPerAddress));
      if (!r.ok) {
        logAi({ feature: "mcp", outcome: "rate_limited", latencyMs: Date.now() - started });
        return rpcError(429, -32000, "Rate limit: at most 60 calls per minute", { "Retry-After": String(Math.max(1, Math.ceil((r.retryAt.getTime() - Date.now()) / 1000))) });
      }
    } catch (err) {
      console.error("mcp limit failed", (err as Error)?.message);
      return rpcError(503, -32603, "Temporarily unavailable");
    }
  }
  let reply;
  try {
    reply = await handleMcp(message, req.headers.get("mcp-protocol-version"), {
      events: listedEvents,
      availability: async (eventId) => {
        const a = await fetchCoreAvailability(eventId);
        if (a.state !== "ok") return null;
        const load = readAnswer(a.data, a.data.version);
        return load.state === "ok" ? load.data : null;
      },
      origin: webOrigin(),
      now: new Date(),
    });
  } catch (err) {
    console.error("mcp failed", (err as Error)?.name, String((err as Error)?.message ?? "").slice(0, 160));
    return rpcError(500, -32603, "Internal error");
  }
  const m = message as { method?: string; params?: { name?: string } };
  logAi({
    feature: "mcp",
    outcome: reply.status === 200 ? "ok" : String(reply.status),
    latencyMs: Date.now() - started,
    detail: { method: String(m?.method ?? "").slice(0, 40), tool: String(m?.params?.name ?? "").slice(0, 40) },
  });
  if (reply.body === undefined) return new Response(null, { status: reply.status, headers });
  return Response.json(reply.body, { status: reply.status, headers });
}

export function GET() {
  return new Response(null, { status: 405, headers: { ...headers, Allow: "POST" } });
}

export const DELETE = GET;
