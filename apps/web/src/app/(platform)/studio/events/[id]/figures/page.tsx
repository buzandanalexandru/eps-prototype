// Studio's Sales screen (step 10, G1 Real): an event's paid orders, tickets, gross, platform fees
// and net per product, per day (Europe/Bucharest) and per shop, with upgrades and resale as their
// own lines and the other order states as counts; live while the on-sale runs. Simulated
// (rehearsal) sales only with the Simulated filter, labelled; on by default for sample organisers.
import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { loadEventGraph } from "@/lib/catalogue/domain";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { SalesSummary } from "@/lib/growth/types";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { lt } from "@/lib/studio/text";
import { EventNav } from "@/components/studio/event-nav";
import { SalesLive } from "@/components/studio/sales-live";
import { SampleBadge } from "@/components/studio/studio-header";

export const metadata = { title: "Sales" };
export const dynamic = "force-dynamic";

export default async function FiguresPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const g = await studioTx(s, (c) => loadEventGraph(c, id));
  if (!g) notFound();
  const allowed = ["owner", "admin", "finance", "staff"].includes(s.active.role);
  const sim = !!s.active.is_sample;
  const r = allowed ? await organiserCore<SalesSummary>("GET", `/v1/organiser/events/${id}/sales-summary${sim ? "?simulated=true" : ""}`) : null;
  const productNames = Object.fromEntries(g.products.map((p) => [p.id, lt(p.name, locale) || p.id]));
  const shopNames = Object.fromEntries((g.event.shops ?? []).map((x) => [x.slug, lt(x.name, locale) || x.slug]));
  return (
    <section className="max-w-5xl space-y-6">
      <EventNav g={g} current="figures" />
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="text-xl font-semibold">{t("figuresTitle")}</h2>
        {s.active.is_sample && <SampleBadge />}
      </div>
      <p className="text-sm text-muted-foreground">{t("figuresLead")}</p>
      {!allowed && <p role="alert">{t("roleRefused")}</p>}
      {r && !r.ok && (
        <p role="alert" className="text-sm text-destructive" data-testid="figures-error">
          {t("error", { code: r.code })}
        </p>
      )}
      {allowed && (
        <SalesLive eventId={id} initial={r && r.ok ? r.data : null} initialSimulated={sim} productNames={productNames} shopNames={shopNames} sample={!!s.active.is_sample} />
      )}
    </section>
  );
}
