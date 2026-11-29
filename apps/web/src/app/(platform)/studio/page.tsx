import Link from "next/link";
import { getLocale, getTranslations } from "next-intl/server";
import { listBrands } from "@/lib/organisers/domain";
import { listEvents, loadEventGraphs, PAGE_SIZE } from "@/lib/catalogue/domain";
import { eventReadiness } from "@/lib/catalogue/readiness";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { lt } from "@/lib/studio/text";
import { Card } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { setMarketplaceListedAction } from "./actions";

export const metadata = { title: "Studio" };

export default async function StudioPage() {
  const s = await requireStudio();
  const t = await getTranslations("studio");
  const locale = await getLocale();
  const tg = await getTranslations("growth");
  const { brands, events, listed } = await studioTx(s, async (c) => {
    const brands = await listBrands(c);
    const evs = await listEvents(c, { limit: PAGE_SIZE });
    // One batch of queries for every event's readiness (no query per event).
    const graphs = new Map((await loadEventGraphs(c, evs.map((e) => e.id))).map((g) => [g.event.id, g]));
    const events = evs.map((e) => ({ ...e, problems: eventReadiness(graphs.get(e.id)!).length }));
    const listed = (await c.query<{ marketplace_listed: boolean }>("select marketplace_listed from control.organisers where id = $1", [s.active.id])).rows[0]?.marketplace_listed ?? true;
    return { brands, events, listed };
  });
  const admin = s.active.role === "owner" || s.active.role === "admin";
  return (
    <section className="space-y-6">
      <h1 className="text-2xl font-bold">{t("title")}</h1>
      <Card>
        <h2 className="font-semibold">{t("nav.brands")}</h2>
        <ul className="space-y-1" data-testid="overview-brands">
          {brands.map((b) => (
            <li key={b.id} className="flex flex-wrap gap-2">
              <Link className="font-medium hover:underline" href={`/studio/brands/${b.id}`}>
                {b.name}
              </Link>
              <span className="text-sm text-muted-foreground">/s/{b.slug}</span>
            </li>
          ))}
        </ul>
      </Card>
      <Card>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="font-semibold">{t("nav.events")}</h2>
          <Link href="/studio/events/new" className="text-sm text-primary hover:underline">
            {t("events.new")}
          </Link>
        </div>
        {events.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("events.none")}</p>
        ) : (
          <ul className="divide-y" data-testid="overview-events">
            {events.map((e) => (
              <li key={e.id} className="flex flex-wrap items-center justify-between gap-2 py-2">
                <Link className="min-w-0 font-medium break-words hover:underline" href={`/studio/events/${e.id}`}>
                  {lt(e.name, locale) || e.slug}
                </Link>
                <span className="text-sm text-muted-foreground">
                  {e.brand_name} · {e.problems === 0 ? t("readiness.ready") : t("readiness.count", { n: e.problems })}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Card>
      <Card>
        <h2 className="font-semibold">{tg("marketplaceTitle")}</h2>
        <p className="text-sm" data-testid="marketplace-listed" data-listed={listed ? "yes" : "no"}>
          {listed ? tg("marketplaceOn") : tg("marketplaceOff")}{" "}
          <Link href="/marketplace" className="text-primary hover:underline">
            /marketplace
          </Link>
        </p>
        {admin && (
          <form action={setMarketplaceListedAction.bind(null, !listed)}>
            <Button type="submit" size="sm" variant="outline" data-testid="marketplace-toggle">
              {listed ? tg("marketplaceUnlist") : tg("marketplaceList")}
            </Button>
          </form>
        )}
      </Card>
    </section>
  );
}
