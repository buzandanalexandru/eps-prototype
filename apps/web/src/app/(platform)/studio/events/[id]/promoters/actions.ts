"use server";
// The Promoter Hub's actions (step 10, C6 Thin): promoters, codes and tracked links live in the
// core's sales schema (the codes are checked at hold time there); every call carries the signed-in
// member's own organiser token, and the core checks the role and that the event is theirs.
import { redirect } from "next/navigation";
import { organiserCore } from "@/lib/checkout/studio-core";
import { parseMajor } from "@/lib/pricing/money";
import { requireActive } from "@/lib/studio/context";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const str = (fd: FormData, k: string) => String(fd.get(k) ?? "").trim();

function back(eventId: string, q: Record<string, string>): never {
  redirect(`/studio/events/${eventId}/promoters?${new URLSearchParams(q).toString()}`);
}

type Answer = { ok: true; data: unknown } | { ok: false; code: string; data?: Record<string, unknown> };

function done(eventId: string, r: Answer, ok: Record<string, string>): never {
  if (r.ok) back(eventId, ok);
  const field = typeof r.data?.field === "string" && /^[A-Za-z]{1,30}$/.test(r.data.field) ? r.data.field : "";
  back(eventId, { error: r.code, ...(field ? { field } : {}) });
}

/** "10" or "12,5" percent → basis points. */
function bps(v: string): number | null {
  const m = parseMajor(v);
  return m === null ? null : m;
}

export async function createPromoterAction(eventId: string, fd: FormData) {
  await requireActive();
  if (!UUID.test(eventId)) back(eventId, { error: "not_found" });
  const commission = bps(str(fd, "commission") || "0");
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/promoters`, {
    name: str(fd, "name"),
    kind: ["influencer", "promoter", "partner"].includes(str(fd, "kind")) ? str(fd, "kind") : "influencer",
    commissionBps: commission ?? -1,
  });
  done(eventId, r, { saved: "promoter" });
}

export async function createCodeAction(eventId: string, fd: FormData) {
  await requireActive();
  const kind = str(fd, "kind") === "access" ? "access" : "discount";
  const body: Record<string, unknown> = { code: str(fd, "code"), kind };
  const promoter = str(fd, "promoterId");
  if (UUID.test(promoter)) body.promoterId = promoter;
  if (kind === "discount") {
    const off = str(fd, "off");
    if (str(fd, "offKind") === "amount") body.amountMinor = parseMajor(off) ?? 0;
    else body.percentBps = bps(off) ?? 0;
  } else {
    const shop = str(fd, "shop");
    if (shop) body.shop = shop;
    const unlock = fd.getAll("unlock").map(String).filter((v) => UUID.test(v));
    if (unlock.length) body.unlockProductIds = unlock;
  }
  const max = str(fd, "maxUses");
  if (max) body.maxUses = Number(max);
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/codes`, body);
  done(eventId, r, { saved: "code" });
}

export async function disableCodeAction(eventId: string, codeId: string) {
  await requireActive();
  if (!UUID.test(codeId)) back(eventId, { error: "not_found" });
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/codes/${codeId}/disable`);
  done(eventId, r, { saved: "disabled" });
}

export async function createLinkAction(eventId: string, promoterId: string, fd: FormData) {
  await requireActive();
  if (!UUID.test(promoterId)) back(eventId, { error: "not_found" });
  const shop = str(fd, "shop");
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/promoters/${promoterId}/links`, shop ? { shop } : {});
  done(eventId, r, { saved: "link" });
}

export async function markPaidAction(eventId: string, promoterId: string) {
  await requireActive();
  if (!UUID.test(promoterId)) back(eventId, { error: "not_found" });
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/promoters/${promoterId}/mark-paid`);
  done(eventId, r, { saved: "paid" });
}

export type StatsLinkState = { token?: string; error?: string; at?: number };

/** A new stats link: the token comes back in the action's answer once (never in an address). */
export async function statsLinkAction(eventId: string, promoterId: string, _prev: StatsLinkState): Promise<StatsLinkState> { // eslint-disable-line @typescript-eslint/no-unused-vars
  await requireActive();
  if (!UUID.test(promoterId) || !UUID.test(eventId)) return { error: "not_found", at: Date.now() };
  const r = await organiserCore<{ token: string }>("POST", `/v1/organiser/events/${eventId}/promoters/${promoterId}/stats-link`);
  if (r.ok && /^[A-Za-z0-9_-]{22}$/.test(r.data.token)) return { token: r.data.token, at: Date.now() };
  return { error: r.ok ? "unexpected" : r.code, at: Date.now() };
}

export async function revokeStatsLinkAction(eventId: string, promoterId: string) {
  await requireActive();
  if (!UUID.test(promoterId)) back(eventId, { error: "not_found" });
  const r = await organiserCore("POST", `/v1/organiser/events/${eventId}/promoters/${promoterId}/stats-link/revoke`);
  done(eventId, r, { saved: "revoked" });
}
