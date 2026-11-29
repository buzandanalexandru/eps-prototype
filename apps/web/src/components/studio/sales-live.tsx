"use client";
// The live sales figures (step 10, organiser-dashboard; the promoter hub's leaderboard): rendered
// first from the server's answer, then asked again every 2 seconds while the page is visible (at
// most one update a second), with the Simulated filter. Every number comes from the core's sales
// roll-up; nothing is computed here but sums for display.
import { useCallback, useEffect, useRef, useState } from "react";
import { useLocale, useTranslations } from "next-intl";
import { formatMoney } from "@/lib/pricing/money";
import type { Figures, Row, SalesSummary } from "@/lib/growth/types";
import { useHydrated } from "@/lib/use-hydrated";

const cell = "px-2 py-1 text-right tabular-nums whitespace-nowrap";
const head = "px-2 py-1 text-right font-medium whitespace-nowrap";

export function useSales(eventId: string, initial: SalesSummary | null, simulated: boolean, view: "full" | "leaderboard" = "full") {
  const [data, setData] = useState<SalesSummary | null>(initial);
  const [failed, setFailed] = useState(false);
  const busy = useRef(false);
  const load = useCallback(async () => {
    if (busy.current || document.visibilityState === "hidden") return;
    busy.current = true;
    try {
      const q = new URLSearchParams();
      if (simulated) q.set("simulated", "1");
      if (view === "leaderboard") q.set("view", "leaderboard");
      const r = await fetch(`/api/studio/events/${eventId}/sales${q.size ? `?${q}` : ""}`, { cache: "no-store" });
      if (r.ok) {
        setData((await r.json()) as SalesSummary);
        setFailed(false);
      } else setFailed(true);
    } catch {
      setFailed(true);
    } finally {
      busy.current = false;
    }
  }, [eventId, simulated, view]);
  useEffect(() => {
    // Ask at once (the filter changed), then every 2 s.
    const first = setTimeout(() => void load(), 0);
    const t = setInterval(() => void load(), 2000);
    return () => {
      clearTimeout(first);
      clearInterval(t);
    };
  }, [load]);
  return { data, failed };
}

function Money({ minor, currency, locale, testId }: { minor: number; currency: SalesSummary["currency"]; locale: string; testId?: string }) {
  return <span data-testid={testId}>{formatMoney(minor, currency, locale)}</span>;
}

function Table({ title, keyLabel, rows, label, currency, testId, units }: { title: string; keyLabel: string; rows: Row[]; label: (k: string) => string; currency: SalesSummary["currency"]; testId: string; units?: boolean }) {
  const t = useTranslations("growth");
  const locale = useLocale();
  const total = rows.reduce<Figures>(
    (f, r) => ({ orders: f.orders + r.orders, tickets: f.tickets + r.tickets, grossMinor: f.grossMinor + r.grossMinor, feeMinor: f.feeMinor + r.feeMinor, netMinor: f.netMinor + r.netMinor, discountMinor: f.discountMinor + r.discountMinor }),
    { orders: 0, tickets: 0, grossMinor: 0, feeMinor: 0, netMinor: 0, discountMinor: 0 },
  );
  return (
    <div className="space-y-2">
      <h3 className="font-semibold">{title}</h3>
      <div className="overflow-x-auto rounded-md border">
        <table className="w-full min-w-[32rem] text-sm" data-testid={testId}>
          <thead className="bg-muted/50">
            <tr>
              <th className="px-2 py-1 text-left font-medium">{keyLabel}</th>
              <th className={head}>{t("orders")}</th>
              <th className={head}>{units ? t("units") : t("tickets")}</th>
              <th className={head}>{t("gross")}</th>
              <th className={head}>{t("fees")}</th>
              <th className={head}>{t("net")}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.key} className="border-t" data-testid="row" data-key={r.key}>
                <td className="px-2 py-1 break-words">{label(r.key)}</td>
                <td className={cell} data-testid="row-orders">{r.orders}</td>
                <td className={cell} data-testid="row-tickets">{r.tickets}</td>
                <td className={cell}><Money minor={r.grossMinor} currency={currency} locale={locale} testId="row-gross" /></td>
                <td className={cell}><Money minor={r.feeMinor} currency={currency} locale={locale} /></td>
                <td className={cell}><Money minor={r.netMinor} currency={currency} locale={locale} testId="row-net" /></td>
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td colSpan={6} className="px-2 py-2 text-muted-foreground">
                  {t("noSales")}
                </td>
              </tr>
            )}
          </tbody>
          {rows.length > 0 && (
            <tfoot className="border-t font-semibold">
              <tr data-testid="row-total">
                <td className="px-2 py-1">{t("total")}</td>
                <td className={cell}>{total.orders}</td>
                <td className={cell}>{total.tickets}</td>
                <td className={cell}><Money minor={total.grossMinor} currency={currency} locale={locale} /></td>
                <td className={cell}><Money minor={total.feeMinor} currency={currency} locale={locale} /></td>
                <td className={cell}><Money minor={total.netMinor} currency={currency} locale={locale} /></td>
              </tr>
            </tfoot>
          )}
        </table>
      </div>
    </div>
  );
}

export function SalesLive({
  eventId,
  initial,
  initialSimulated,
  productNames,
  shopNames,
  sample,
}: {
  eventId: string;
  initial: SalesSummary | null;
  initialSimulated: boolean;
  productNames: Record<string, string>;
  shopNames: Record<string, string>;
  sample: boolean;
}) {
  const t = useTranslations("growth");
  const locale = useLocale();
  const [sim, setSim] = useState(initialSimulated);
  const { data, failed } = useSales(eventId, initial, sim);
  const ready = useHydrated();
  const cur = data?.currency ?? "RON";
  const day = (k: string) => new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { timeZone: "UTC", weekday: "short", day: "numeric", month: "short", year: "numeric" }).format(new Date(`${k}T12:00:00Z`));
  const s = data?.sales;
  return (
    <div className="space-y-6" data-testid="sales-live" data-simulated={sim ? "on" : "off"} data-updated={data?.updatedAt ?? ""}>
      <div className="flex flex-wrap items-center gap-3">
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={sim} disabled={!ready} onChange={(e) => setSim(e.target.checked)} data-testid="simulated-filter" />
          {t("simulatedFilter")}
        </label>
        {sim && (
          <span className="rounded-full border border-sky-500/60 bg-sky-100 px-2 py-0.5 text-xs font-semibold text-sky-900 dark:bg-sky-900/30 dark:text-sky-100" data-testid="simulated-label">
            {t("simulatedLabel")}
          </span>
        )}
        {sample && <span className="text-xs text-muted-foreground">{t("sampleFigures")}</span>}
        {failed && (
          <span role="status" className="text-xs text-destructive">
            {t("liveFailed")}
          </span>
        )}
      </div>
      {s && (
        <dl className="grid grid-cols-2 gap-3 sm:grid-cols-5" data-testid="sales-totals">
          {(
            [
              ["orders", String(s.orders), "total-orders"],
              ["tickets", String(s.tickets), "total-tickets"],
              ["gross", formatMoney(s.grossMinor, cur, locale), "total-gross"],
              ["fees", formatMoney(s.feeMinor, cur, locale), "total-fees"],
              ["net", formatMoney(s.netMinor, cur, locale), "total-net"],
            ] as const
          ).map(([k, v, id]) => (
            <div key={k} className="min-w-0 rounded-md border p-3">
              <dt className="text-xs text-muted-foreground">{t(k)}</dt>
              <dd className="text-lg font-semibold break-words tabular-nums" data-testid={id}>
                {v}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {s && sim && data!.simulated.orders > 0 && (
        <p className="text-sm" data-testid="simulated-subtotal">
          {t("simulatedSubtotal", { orders: data!.simulated.orders, net: formatMoney(data!.simulated.netMinor, cur, locale) })}
        </p>
      )}
      {s && s.discountMinor > 0 && <p className="text-sm">{t("discountsGiven", { amount: formatMoney(s.discountMinor, cur, locale) })}</p>}
      {data && (
        <>
          <Table title={t("byProduct")} keyLabel={t("product")} rows={data.byProduct} label={(k) => productNames[k] ?? k} currency={cur} testId="by-product" units />
          <Table title={t("byDay")} keyLabel={t("day")} rows={data.byDay} label={day} currency={cur} testId="by-day" />
          <Table title={t("byShop")} keyLabel={t("shop")} rows={data.byShop} label={(k) => (k === "" ? t("mainShop") : (shopNames[k] ?? k))} currency={cur} testId="by-shop" />
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="rounded-md border p-3 text-sm" data-testid="upgrades-line">
              <p className="font-semibold">{t("upgrades")}</p>
              <p>{t("otherLine", { orders: data.upgrades.orders, gross: formatMoney(data.upgrades.grossMinor, cur, locale), net: formatMoney(data.upgrades.netMinor, cur, locale) })}</p>
            </div>
            <div className="rounded-md border p-3 text-sm" data-testid="resale-line">
              <p className="font-semibold">{t("resale")}</p>
              <p>{t("resaleLine", { orders: data.resale.orders, gross: formatMoney(data.resale.grossMinor, cur, locale), net: formatMoney(data.resale.netMinor, cur, locale) })}</p>
            </div>
          </div>
          <p className="text-xs text-muted-foreground" data-testid="states">
            {t("states", {
              held: (data.states.held ?? 0) + (data.states.paying ?? 0),
              failed: data.states.payment_failed ?? 0,
              expired: data.states.expired ?? 0,
              cancelled: data.states.cancelled ?? 0,
              refunded: data.states.refunded ?? 0,
            })}
          </p>
          <p className="text-xs text-muted-foreground">{t("countingRule")}</p>
        </>
      )}
    </div>
  );
}

/** The promoter leaderboard (live, the same figures): ranked by tickets, then net. */
export function Leaderboard({ eventId, initial, initialSimulated }: { eventId: string; initial: SalesSummary | null; initialSimulated: boolean }) {
  const t = useTranslations("growth");
  const locale = useLocale();
  const [sim, setSim] = useState(initialSimulated);
  const { data } = useSales(eventId, initial, sim, "leaderboard");
  const ready = useHydrated();
  const rows = data?.promoters ?? [];
  const cur = data?.currency ?? "RON";
  return (
    <div className="space-y-2" data-testid="leaderboard" data-simulated={sim ? "on" : "off"}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{t("leaderboard")}</h2>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={sim} disabled={!ready} onChange={(e) => setSim(e.target.checked)} data-testid="leaderboard-simulated" />
          {t("simulatedFilter")}
        </label>
      </div>
      <ol className="space-y-1">
        {rows.map((p, i) => (
          <li key={p.promoterId} className="flex flex-wrap items-baseline justify-between gap-2 rounded-md border px-3 py-2 text-sm" data-testid="leader" data-promoter={p.promoterId}>
            <span className="min-w-0 break-words">
              <span className="font-semibold">{i + 1}.</span> {p.name}
            </span>
            <span className="tabular-nums">
              <span data-testid="leader-tickets">{t("ticketsN", { n: p.tickets })}</span> · {formatMoney(p.netMinor, cur, locale)}
            </span>
          </li>
        ))}
        {rows.length === 0 && <li className="text-sm text-muted-foreground">{t("noPromoters")}</li>}
      </ol>
      {sim && <p className="text-xs text-muted-foreground">{t("leaderboardSimulated")}</p>}
    </div>
  );
}
