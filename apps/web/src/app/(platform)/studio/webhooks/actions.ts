"use server";
// Studio's webhook actions (step 10, G5 Thin). Endpoints live in the core's sales schema; a new or
// rotated secret comes back in the action's answer once (never in an address or a log).
import { redirect } from "next/navigation";
import { organiserCore } from "@/lib/checkout/studio-core";
import { requireActive } from "@/lib/studio/context";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const TYPES = ["order.paid", "order.issued", "order.expired", "order.refunded", "order.cancelled"];

export type SecretState = { secret?: string; error?: string; at?: number };

export async function createWebhookAction(prev: SecretState, fd: FormData): Promise<SecretState> {
  await requireActive();
  const types = fd.getAll("eventTypes").map(String).filter((t) => TYPES.includes(t));
  const r = await organiserCore<{ secret: string }>("POST", "/v1/organiser/webhooks", { url: String(fd.get("url") ?? "").trim(), eventTypes: types.length ? types : ["order.paid"] });
  if (!r.ok) return { error: r.code, at: Date.now() };
  return { secret: r.data.secret, at: Date.now() };
}

export async function rotateWebhookAction(id: string, _prev: SecretState): Promise<SecretState> { // eslint-disable-line @typescript-eslint/no-unused-vars
  await requireActive();
  if (!UUID.test(id)) return { error: "not_found", at: Date.now() };
  const r = await organiserCore<{ secret: string }>("POST", `/v1/organiser/webhooks/${id}/rotate`);
  if (!r.ok) return { error: r.code, at: Date.now() };
  return { secret: r.data.secret, at: Date.now() };
}

function back(q: Record<string, string>): never {
  redirect(`/studio/webhooks?${new URLSearchParams(q)}`);
}

export async function testWebhookAction(id: string) {
  await requireActive();
  const r = UUID.test(id) ? await organiserCore("POST", `/v1/organiser/webhooks/${id}/test`) : { ok: false as const, code: "not_found" };
  back(r.ok ? { saved: "test" } : { error: r.code });
}

export async function setWebhookStateAction(id: string, active: boolean) {
  await requireActive();
  const r = UUID.test(id) ? await organiserCore("POST", `/v1/organiser/webhooks/${id}/state`, { active }) : { ok: false as const, code: "not_found" };
  back(r.ok ? { saved: active ? "on" : "off" } : { error: r.code });
}

export async function deleteWebhookAction(id: string) {
  await requireActive();
  const r = UUID.test(id) ? await organiserCore("DELETE", `/v1/organiser/webhooks/${id}`) : { ok: false as const, code: "not_found" };
  back(r.ok ? { saved: "deleted" } : { error: r.code });
}

export async function redeliverAction(id: string) {
  await requireActive();
  const r = UUID.test(id) ? await organiserCore("POST", `/v1/organiser/webhook-deliveries/${id}/redeliver`) : { ok: false as const, code: "not_found" };
  back(r.ok ? { saved: "redeliver" } : { error: r.code });
}
