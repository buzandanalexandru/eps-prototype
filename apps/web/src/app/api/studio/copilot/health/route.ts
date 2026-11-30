// GET /api/studio/copilot/health[?feature=concierge] (step 11): the owner's check that the real
// Claude API answers on this deployment, right after a deploy. Owners only, 5 checks per organiser
// per hour. One tiny call (no tools, 16 output tokens); it reports the model that answered, the
// latency and, on failure, the error class and HTTP status. Without a key it says the demo model
// is in use and makes no call.
import { NextResponse } from "next/server";
import { DomainError } from "@/lib/errors";
import { requireActive, studioTx } from "@/lib/studio/context";
import { aiConfigured, newModelClient } from "@/lib/ai/client";
import { ClaudeModelClient } from "@/lib/ai/claude-client";
import { modelFor } from "@/lib/ai/config";
import { hit } from "@/lib/ai/limits";
import { ModelUnavailableError } from "@/lib/ai/model-client";
import { logAi } from "@/lib/ai/metrics";

export const dynamic = "force-dynamic";

const headers = { "Cache-Control": "private, no-store" };

export async function GET(req: Request) {
  let s;
  try {
    s = await requireActive();
  } catch (err) {
    return NextResponse.json({ code: err instanceof DomainError ? err.code : "signed_out" }, { status: 401, headers });
  }
  if (s.active.role !== "owner") return NextResponse.json({ code: "owner_only" }, { status: 403, headers });
  const feature = new URL(req.url).searchParams.get("feature") === "concierge" ? "concierge" : "copilot";
  if (!aiConfigured()) return NextResponse.json({ configured: false, mode: "demo", model: null }, { headers });
  const studio = s;
  const limit = await studioTx(studio, (c) => hit(c, `copilot_health:${studio.active.id}`, [5, 3600]));
  if (!limit.ok) return NextResponse.json({ code: "rate_limited", retryAt: limit.retryAt.toISOString() }, { status: 429, headers });
  const client = newModelClient();
  const started = Date.now();
  try {
    if (!(client instanceof ClaudeModelClient)) throw new Error("not the Claude client");
    const r = await client.probe(feature);
    const latencyMs = Date.now() - started;
    logAi({ feature, outcome: "health_ok", model: r.model, latencyMs });
    return NextResponse.json({ configured: true, ok: true, feature, requestedModel: modelFor(feature), model: r.model, stopReason: r.stopReason, latencyMs, usage: r.usage }, { headers });
  } catch (err) {
    const latencyMs = Date.now() - started;
    const detail = err instanceof ModelUnavailableError ? { reason: err.reason, ...err.detail } : { reason: "error", type: (err as Error)?.name ?? "unknown", message: String((err as Error)?.message ?? "").slice(0, 160) };
    logAi({ feature, outcome: "health_failed", latencyMs, detail: { reason: detail.reason, status: "status" in detail ? (detail.status ?? 0) : 0, error: detail.type ?? "" } });
    return NextResponse.json({ configured: true, ok: false, feature, requestedModel: modelFor(feature), latencyMs, error: detail }, { status: 502, headers });
  }
}
