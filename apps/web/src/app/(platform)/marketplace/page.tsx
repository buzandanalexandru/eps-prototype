// The public marketplace (step 10, A4 Thin): every organiser's published events that are listed,
// each with its dates, venue, organiser brand and lowest all-in price now, linking to the brand's
// own shop. Sample organisers' events carry the sample data label. Nothing of a draft appears.
import type { Metadata } from "next";
import { getLocale, getTranslations } from "next-intl/server";
import Link from "next/link";
import { getMarketplace, MARKETPLACE_PAGE } from "@/lib/growth/marketplace";
import { shopEventFromSnapshot } from "@/lib/storefront/shop-view";
import { fromPriceAt } from "@/lib/storefront/sale-view";
import { formatMoney } from "@/lib/pricing/money";

export const dynamic = "force-dynamic";
export const metadata: Metadata = { title: "Marketplace" };

export default async function MarketplacePage({ searchParams }: { searchParams: Promise<{ page?: string }> }) {
  const page = Math.min(Math.max(Number((await searchParams).page) || 1, 1), 300);
  const t = await getTranslations("growth");
  const locale = (await getLocale()) === "ro" ? "ro" : "en";
  const now = new Date();
  let entries: Awaited<ReturnType<typeof getMarketplace>> = [];
  let failed = false;
  try {
    entries = await getMarketplace(page);
  } catch {
    failed = true;
  }
  const more = entries.length > MARKETPLACE_PAGE;
  entries = entries.slice(0, MARKETPLACE_PAGE);
  const date = (iso: string, tz: string) => new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: tz }).format(new Date(iso));
  return (
    <section className="space-y-6">
      <h1 className="text-2xl font-bold">{t("marketplaceTitle")}</h1>
      <p className="text-sm text-muted-foreground">{t("marketplaceLead")}</p>
      {failed && <p role="status">{t("marketplaceFailed")}</p>}
      <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2" data-testid="marketplace">
        {entries.map((e) => {
          const ev = shopEventFromSnapshot(e.snapshot, null, now);
          const from = fromPriceAt(ev, now, null);
          const name = ev.name[locale] || ev.name.ro || ev.name.en;
          const lang = e.snapshot.event ? locale : "ro";
          const href = `/s/${e.brandSlug}/${lang}/e/${ev.slug}`;
          return (
            <li key={e.eventId} className="min-w-0 space-y-2 rounded-lg border p-4" data-testid="market-card" data-event={e.eventId} data-brand={e.brandSlug}>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="min-w-0 text-lg font-semibold break-words">{name}</h2>
                {e.isSample && (
                  <span className="rounded-full border border-amber-500/60 bg-amber-100 px-2 py-0.5 text-xs font-semibold text-amber-900 dark:bg-amber-900/30 dark:text-amber-200" data-testid="market-sample">
                    {t("sampleData")}
                  </span>
                )}
              </div>
              <p className="text-sm">
                {date(ev.startsAt, ev.timezone)}
                {ev.venue ? ` · ${ev.venue.name}` : ""}
              </p>
              <p className="text-sm text-muted-foreground">{e.brandName}</p>
              {from && (
                <p className="text-sm font-semibold" data-testid="market-price">
                  {from.upcoming ? t("fromUpcoming", { price: formatMoney(from.allInMinor, ev.currency, locale) }) : t("fromPrice", { price: formatMoney(from.allInMinor, ev.currency, locale) })}
                </p>
              )}
              <a href={href} className="inline-flex min-h-11 items-center text-sm font-semibold text-primary hover:underline" data-testid="market-link">
                {t("toShop", { brand: e.brandName })}
              </a>
            </li>
          );
        })}
        {!failed && entries.length === 0 && <li className="text-sm text-muted-foreground">{t("marketplaceEmpty")}</li>}
      </ul>
      <nav className="flex gap-4 text-sm" aria-label={t("marketplaceTitle")}>
        {page > 1 && (
          <Link href={page === 2 ? "/marketplace" : `/marketplace?page=${page - 1}`} className="text-primary hover:underline">
            {t("previousPage")}
          </Link>
        )}
        {more && (
          <Link href={`/marketplace?page=${page + 1}`} className="text-primary hover:underline" data-testid="market-next">
            {t("nextPage")}
          </Link>
        )}
      </nav>
    </section>
  );
}
