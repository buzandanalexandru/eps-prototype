"use server";
// Studio's lottery actions (step 9, E9): create (opening and closing in the event's time zone),
// draw once, draw next for unused codes, end. The core decides and records everything.
import { redirect } from "next/navigation";
import { organiserCore } from "@/lib/checkout/studio-core";
import { zonedToUtc } from "@/lib/catalogue/time";
import { requireActive } from "@/lib/studio/context";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function back(eventId: string, r: { ok: boolean; code?: string }, extra = ""): never {
  if (r.ok) redirect(`/studio/events/${eventId}/lottery?saved=1${extra}`);
  redirect(`/studio/events/${eventId}/lottery?error=${encodeURIComponent((r as { code: string }).code || "EPS-UNAVAILABLE")}`);
}

function validZone(tz: string): string {
  try {
    new Intl.DateTimeFormat("en", { timeZone: tz });
    return tz;
  } catch {
    return "Europe/Bucharest";
  }
}

export async function createLotteryAction(eventId: string, tz: string, fd: FormData) {
  await requireActive();
  if (!UUID.test(eventId)) redirect("/studio/events");
  const zone = validZone(tz);
  const opens = zonedToUtc(String(fd.get("opensAt") ?? ""), zone);
  const closes = zonedToUtc(String(fd.get("closesAt") ?? ""), zone);
  const n = (k: string) => Math.round(Number(String(fd.get(k) ?? "").trim()) || 0);
  if (!opens || !closes) redirect(`/studio/events/${eventId}/lottery?error=invalid_request`);
  const body = {
    productId: String(fd.get("productId") ?? ""),
    name: String(fd.get("name") ?? "").trim().slice(0, 80),
    opensAt: opens.toISOString(),
    closesAt: closes.toISOString(),
    tickets: n("tickets"),
    maxPerPerson: n("maxPerPerson"),
    purchaseHours: n("purchaseHours") || 48,
  };
  back(eventId, await organiserCore("POST", `/v1/organiser/events/${eventId}/lotteries`, body));
}

export async function drawLotteryAction(eventId: string, lotteryId: string) {
  await requireActive();
  if (!UUID.test(eventId) || !UUID.test(lotteryId)) redirect("/studio/events");
  back(eventId, await organiserCore("POST", `/v1/organiser/lotteries/${lotteryId}/draw`));
}

export async function drawNextLotteryAction(eventId: string, lotteryId: string) {
  await requireActive();
  if (!UUID.test(eventId) || !UUID.test(lotteryId)) redirect("/studio/events");
  const r = await organiserCore<{ added: number }>("POST", `/v1/organiser/lotteries/${lotteryId}/draw-next`);
  back(eventId, r, r.ok ? `&added=${r.data.added}` : "");
}

export async function endLotteryAction(eventId: string, lotteryId: string) {
  await requireActive();
  if (!UUID.test(eventId) || !UUID.test(lotteryId)) redirect("/studio/events");
  back(eventId, await organiserCore("POST", `/v1/organiser/lotteries/${lotteryId}/end`));
}
