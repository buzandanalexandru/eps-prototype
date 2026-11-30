// POST /api/studio/copilot (step 11, H1): runs the organiser copilot on a brief and streams its
// progress as JSON lines ({type:"progress"} per part, then one {type:"done"}). Owners and admins of
// the active organiser only, same-origin only, at most 10 runs per organiser and per user per hour,
// within the daily AI budget. The draft is saved in the organiser's own scope and never published.
import * as z from "zod";
import { NextResponse } from "next/server";
import { getBrand, getFeePolicy } from "@/lib/organisers/domain";
import { getAppPool } from "@/lib/db/pool";
import { withTx } from "@/lib/db/tx";
import { DomainError, fromPgError } from "@/lib/errors";
import { assertCanDesign, sameOrigin } from "@/lib/storefront/access";
import { requireActive, studioTx } from "@/lib/studio/context";
import { TEMPLATE_IDS } from "@/lib/storefront/templates";
import { LIMITS, MAX_BRIEF, costMicros } from "@/lib/ai/config";
import { newModelClient } from "@/lib/ai/client";
import { budgetOpen, hit, spend, unhit } from "@/lib/ai/limits";
import { logAi } from "@/lib/ai/metrics";
import { runCopilot, type CopilotContext } from "@/lib/ai/copilot/run";
import { todayIn } from "@/lib/ai/copilot/proposal";
import { DraftRefused, saveCopilotDraft, type DraftSummary } from "@/lib/ai/copilot/save";

export const dynamic = "force-dynamic";
export const maxDuration = 300;
/** A run stops starting model turns after this (each turn is cut to the time left). */
const DEADLINE_MS = 200_000;

const body = z.object({ brandId: z.uuid(), brief: z.string().trim().min(1).max(MAX_BRIEF) });
const headers = { "Cache-Control": "private, no-store" };
const json = (status: number, b: Record<string, unknown>) => NextResponse.json(b, { status, headers });

export async function POST(req: Request) {
  if (!sameOrigin(req)) return json(403, { code: "forbidden" });
  const started = Date.now();
  let s;
  try {
    s = await requireActive();
    assertCanDesign(s.active.role);
  } catch (err) {
    const code = err instanceof DomainError ? err.code : "signed_out";
    return json(code === "designer_only" ? 403 : 401, { code });
  }
  const raw = await req.json().catch(() => null);
  const parsed = body.safeParse(raw);
  if (!parsed.success) {
    const tooLong = typeof (raw as { brief?: unknown })?.brief === "string" && (raw as { brief: string }).brief.trim().length > MAX_BRIEF;
    return json(422, { code: tooLong ? "brief_too_long" : "invalid", params: { max: MAX_BRIEF } });
  }
  const { brief, brandId } = parsed.data;
  const orgId = s.active.id;
  const studio = s;

  // Limits first (each counted, so a burst is refused), then the organiser's own context.
  let ctx: CopilotContext;
  try {
    const refused = await studioTx(studio, async (c) => {
      const org = await hit(c, `copilot_org:${orgId}`, LIMITS.copilotPerOrganiser);
      if (!org.ok) return { code: "rate_limited", retryAt: org.retryAt };
      const user = await hit(c, `copilot_user:${studio.user.id.replace(/[^A-Za-z0-9_-]/g, "")}`, LIMITS.copilotPerUser);
      if (!user.ok) {
        await unhit(c, `copilot_org:${orgId}`, LIMITS.copilotPerOrganiser[1]);
        return { code: "rate_limited", retryAt: user.retryAt };
      }
      const budget = await budgetOpen(c, "copilot", orgId);
      if (!budget.ok) return { code: "budget", retryAt: budget.retryAt };
      return null;
    });
    if (refused) {
      logAi({ feature: "copilot", outcome: refused.code, latencyMs: Date.now() - started });
      return json(429, { code: refused.code, retryAt: refused.retryAt.toISOString() });
    }
    const loaded = await studioTx(studio, async (c) => ({ brand: await getBrand(c, brandId), policy: await getFeePolicy(c) }));
    if (!loaded.brand) return json(404, { code: "not_found" });
    ctx = {
      organiserName: studio.active.name,
      brandName: loaded.brand.name,
      languages: loaded.brand.languages,
      currency: loaded.brand.currency,
      feePolicy: loaded.policy,
      today: todayIn("Europe/Bucharest"),
      templates: TEMPLATE_IDS,
    };
  } catch (err) {
    // Counting failed: fail closed.
    console.error("copilot limits failed", (err as Error)?.message);
    return json(503, { code: "unavailable" });
  }

  const client = newModelClient();
  const demo = client.kind !== "claude";
  const encoder = new TextEncoder();
  // The client may go away (a closed tab): the run stops at its next turn and writes stop quietly.
  const abort = new AbortController();
  req.signal.addEventListener("abort", () => abort.abort(), { once: true });
  let closed = false;
  const stream = new ReadableStream<Uint8Array>({
    cancel() {
      closed = true;
      abort.abort();
    },
    async start(controller) {
      const write = (x: Record<string, unknown>) => {
        if (closed) return;
        try {
          controller.enqueue(encoder.encode(JSON.stringify(x) + "\n"));
        } catch {
          closed = true;
        }
      };
      write({ type: "start", demo });
      let summary: DraftSummary | null = null;
      let cost = 0;
      let served = "";
      try {
        const result = await runCopilot({
          client,
          brief,
          ctx,
          // Within the route's maxDuration (300 s), leaving room for the save.
          deadline: started + DEADLINE_MS,
          signal: abort.signal,
          onProgress: (e) => write({ type: "progress", ...e }),
          onUsage: async (u, model) => {
            served = model;
            const c = demo ? 0 : costMicros(model, u);
            cost += c;
            await withTx(getAppPool(), {}, (tx) => spend(tx, "copilot", orgId, c));
          },
          save: async (drafts) => {
            try {
              summary = await studioTx(studio, (c) => saveCopilotDraft(c, { brandId, userId: studio.user.id, brief, model: served || "unknown", demo, drafts }));
              return { ok: true, eventId: summary.eventId };
            } catch (err) {
              if (err instanceof DraftRefused) return { ok: false, issues: err.issues };
              throw err;
            }
          },
        });
        logAi({
          feature: "copilot",
          outcome: result.status,
          model: result.model,
          demo,
          turns: result.turns,
          repairs: result.repairs,
          usage: result.usage,
          costMicros: cost,
          latencyMs: Date.now() - started,
          detail:
            result.status === "invalid"
              ? { failed: result.failed.join(",") }
              : result.status === "unavailable"
                ? { reason: result.reason ?? "", status: result.error?.status ?? 0, error: result.error?.type ?? "", message: result.error?.message ?? "" }
                : undefined,
        });
        if (result.status === "saved") write({ type: "done", status: "saved", summary });
        else if (result.status === "invalid") write({ type: "done", status: "invalid", failed: result.failed });
        else write({ type: "done", status: result.status });
      } catch (err) {
        const d = err instanceof DomainError ? err : fromPgError(err);
        const e = err as { name?: string; code?: string; message?: string };
        logAi({
          feature: "copilot",
          outcome: "error",
          demo,
          latencyMs: Date.now() - started,
          costMicros: cost,
          detail: { code: d?.code ?? "unexpected", error: e?.name ?? typeof err, pg: typeof e?.code === "string" ? e.code : "", message: String(e?.message ?? "").slice(0, 160) },
        });
        write({ type: "done", status: d?.code === "draft_conflict" ? "conflict" : "unavailable" });
      }
      if (!closed) {
        closed = true;
        try {
          controller.close();
        } catch {
          /* already closed by the client */
        }
      }
    },
  });
  return new Response(stream, { headers: { ...headers, "Content-Type": "application/x-ndjson; charset=utf-8", "X-Content-Type-Options": "nosniff" } });
}
