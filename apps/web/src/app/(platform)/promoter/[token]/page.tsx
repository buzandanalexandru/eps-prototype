// A promoter's read-only stats page (step 10, promoter-hub): the organiser shares this revocable
// link; it shows that promoter only their own codes, links and real paid sales, never other
// promoters or any buyer. An unknown, replaced or revoked link shows nothing (404).
import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { coreBaseUrl } from "@/lib/core/url";
import { formatMoney } from "@/lib/pricing/money";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Promoter stats", robots: { index: false, follow: false, nocache: true } };

type Stats = { name: string; kind: string; orders: number; tickets: number; netMinor: number; codes: { code: string; uses: number }[] | null; links: string[]; commissionBps: number; owedMinor: number; currency: "RON" | "EUR" };

export default async function PromoterStatsPage({ params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  if (!/^[A-Za-z0-9_-]{22}$/.test(token)) notFound();
  const base = coreBaseUrl();
  if (!base) notFound();
  let st: Stats | null = null;
  try {
    const r = await fetch(`${base}/v1/public/promoter-stats/${token}`, { cache: "no-store", signal: AbortSignal.timeout(8000) });
    if (r.ok) st = (await r.json()) as Stats;
  } catch {}
  if (!st) notFound();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  return (
    <section className="mx-auto max-w-xl space-y-4" data-testid="promoter-stats">
      <h1 className="text-2xl font-bold break-words">{t("statsTitle", { name: st.name })}</h1>
      <p className="text-sm text-muted-foreground">{t("statsLead")}</p>
      <dl className="grid grid-cols-3 gap-3">
        <div className="rounded-md border p-3">
          <dt className="text-xs text-muted-foreground">{t("orders")}</dt>
          <dd className="text-lg font-semibold" data-testid="stats-orders">{st.orders}</dd>
        </div>
        <div className="rounded-md border p-3">
          <dt className="text-xs text-muted-foreground">{t("tickets")}</dt>
          <dd className="text-lg font-semibold" data-testid="stats-tickets">{st.tickets}</dd>
        </div>
        <div className="min-w-0 rounded-md border p-3">
          <dt className="text-xs text-muted-foreground">{t("net")}</dt>
          <dd className="text-lg font-semibold break-words">{formatMoney(st.netMinor, st.currency, locale)}</dd>
        </div>
      </dl>
      <ul className="space-y-1 text-sm">
        {(st.codes ?? []).map((c) => (
          <li key={c.code}>
            <code className="font-semibold">{c.code}</code> · {t("usesPlain", { n: c.uses })}
          </li>
        ))}
        {st.links.map((l) => (
          <li key={l}>
            ref=<code>{l}</code>
          </li>
        ))}
      </ul>
      <p className="text-sm">{t("statsCommission", { amount: formatMoney(st.owedMinor, st.currency, locale) })}</p>
    </section>
  );
}
