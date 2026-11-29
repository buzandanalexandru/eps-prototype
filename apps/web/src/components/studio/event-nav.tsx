import Link from "next/link";
import { getLocale, getTranslations } from "next-intl/server";
import type { EventGraph } from "@/lib/catalogue/domain";
import { lt } from "@/lib/studio/text";

export async function EventNav({ g, current }: { g: EventGraph; current: "details" | "products" | "pools" | "sales" | "door" | "lottery" | "shops" | "promoters" | "figures" }) {
  const t = await getTranslations("events");
  const td = await getTranslations("door");
  const tg = await getTranslations("growth");
  const locale = await getLocale();
  const base = `/studio/events/${g.event.id}`;
  const tabs = [
    ["details", base, t("tabs.details")],
    ["products", `${base}/products`, t("tabs.products")],
    ["pools", `${base}/pools`, t("tabs.pools")],
    ["sales", `${base}/sales`, t("tabs.sales")],
    ["lottery", `${base}/lottery`, t("tabs.lottery")],
    // Step 10: the event's extra shops, promoters and codes, and its sales figures.
    ["shops", `${base}/shops`, tg("tabs.shops")],
    ["promoters", `${base}/promoters`, tg("tabs.promoters")],
    ["figures", `${base}/figures`, tg("tabs.figures")],
  ] as const;
  return (
    <div className="space-y-2">
      <p className="text-sm text-muted-foreground">
        <Link href="/studio/events" className="hover:underline">
          {t("title")}
        </Link>{" "}
        · {g.brand.name}
      </p>
      <h1 className="text-2xl font-bold break-words" data-testid="event-title">
        {lt(g.event.name, locale) || g.event.slug}
      </h1>
      <nav className="flex flex-wrap gap-4 border-b text-sm" aria-label={t("tabs.label")}>
        {tabs.map(([k, href, label]) => (
          <Link key={k} href={href} aria-current={current === k ? "page" : undefined} className={`-mb-px border-b-2 pb-1 ${current === k ? "border-primary font-semibold" : "border-transparent"}`}>
            {label}
          </Link>
        ))}
        {g.event.status === "published" && (
          <Link href={`${base}/door`} aria-current={current === "door" ? "page" : undefined} className={`-mb-px border-b-2 pb-1 ${current === "door" ? "border-primary font-semibold" : "border-transparent"}`} data-testid="event-door-link">
            {td("summaryTab")}
          </Link>
        )}
      </nav>
    </div>
  );
}
