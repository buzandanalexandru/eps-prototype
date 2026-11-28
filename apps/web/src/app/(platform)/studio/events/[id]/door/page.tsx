// Studio's door summary (step 7 review M6, D-d): entries, conflicts, scans refused by reason (on the
// server and on the devices: screenshots, forgeries, other events), the issuing backlog, and every
// door device with its last sync, and Revoke.
import { notFound } from "next/navigation";
import Link from "next/link";
import { getLocale, getTranslations } from "next-intl/server";
import { loadEventGraph } from "@/lib/catalogue/domain";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { components } from "@/lib/core/schema";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { EventNav } from "@/components/studio/event-nav";
import { RetryRefresh } from "@/components/studio/retry-refresh";
import { revokeDeviceAction } from "./actions";

export const metadata = { title: "Door" };
export const dynamic = "force-dynamic";

type Summary = components["schemas"]["DoorSummary"];

export default async function DoorSummaryPage({ params, searchParams }: { params: Promise<{ id: string }>; searchParams: Promise<Record<string, string | undefined>> }) {
  const { id } = await params;
  const sp = await searchParams;
  const s = await requireStudio();
  const g = await studioTx(s, (c) => loadEventGraph(c, id));
  if (!g) notFound();
  const t = await getTranslations("door");
  const locale = await getLocale();
  const r = await organiserCore<Summary>("GET", `/v1/organiser/events/${id}/door/summary`);
  const fmt = (iso?: string) => (iso ? new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { dateStyle: "medium", timeStyle: "short", timeZone: g.event.timezone }).format(new Date(iso)) : "—");
  const reasons = (m: Record<string, number>) =>
    Object.entries(m)
      .filter(([, n]) => n > 0)
      .map(([k, n]) => `${t(`why_${k}` as "why_stale")}: ${n}`)
      .join(" · ") || "—";
  return (
    <section className="space-y-4">
      <EventNav g={g} current="door" />
      <p className="text-sm">
        <Link href={`/door/${id}`} className="font-semibold underline" data-testid="open-door-page">
          {t("openDoor")}
        </Link>
      </p>
      {sp.revoked && <p role="status">{t("revokedDone")}</p>}
      {sp.error && <p role="alert">{t("unreachable")}</p>}
      {!r.ok ? (
        <p role="alert" data-testid="door-summary-unreachable">
          {t("unreachable")}
          <RetryRefresh />
        </p>
      ) : (
        <>
          <dl className="grid gap-2 sm:grid-cols-2" data-testid="door-summary">
            <div className="rounded-lg border p-3">
              <dt className="text-sm text-muted-foreground">{t("entries")}</dt>
              <dd className="text-2xl font-bold" data-testid="door-entries">{r.data.entries}</dd>
            </div>
            <div className="rounded-lg border p-3">
              <dt className="text-sm text-muted-foreground">{t("conflicts")}</dt>
              <dd className="text-2xl font-bold">{r.data.conflicts}</dd>
            </div>
            <div className="rounded-lg border p-3 sm:col-span-2">
              <dt className="text-sm text-muted-foreground">{t("refusedOnDevices")}</dt>
              <dd className="break-words" data-testid="door-refused-devices">{reasons(r.data.rejectedOnDevice)}</dd>
            </div>
            <div className="rounded-lg border p-3 sm:col-span-2">
              <dt className="text-sm text-muted-foreground">{t("refusedOnServer")}</dt>
              <dd className="break-words">{reasons(r.data.rejectedOnServer)}</dd>
            </div>
          </dl>
          <h2 className="text-lg font-semibold">{t("devices")}</h2>
          {r.data.devices.length === 0 && <p className="text-sm text-muted-foreground">{t("noDevices")}</p>}
          <ul className="space-y-2">
            {r.data.devices.map((d) => (
              <li key={d.deviceId} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm" data-testid="door-device" data-device-id={d.deviceId} data-stale={d.stale ? "true" : "false"}>
                <span className="break-words">
                  <b>{d.gate}</b> · {t("lastSyncAt", { at: fmt(d.lastSyncAt) })}
                  {d.stale && ` · ${t("staleDevice")}`}
                  {d.revokedAt && ` · ${t("revokedAt", { at: fmt(d.revokedAt) })}`}
                </span>
                {!d.revokedAt && (
                  <form action={revokeDeviceAction}>
                    <input type="hidden" name="event" value={id} />
                    <input type="hidden" name="device" value={d.deviceId} />
                    <button type="submit" className="rounded-md border px-3 py-1.5 font-semibold" data-testid="revoke-device">
                      {t("revoke")}
                    </button>
                  </form>
                )}
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}
