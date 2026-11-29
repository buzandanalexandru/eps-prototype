// Studio's Promoter Hub (step 10, C6 Thin): promoters, influencers and partners of an event, each
// with discount codes, tracked links and a commission rate; plain promo and access codes; the live
// leaderboard; the payouts list (commission owed, marked paid as a record: no money moves); and a
// revocable read-only stats link per promoter.
import { headers } from "next/headers";
import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { loadEventGraph } from "@/lib/catalogue/domain";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { PromoCode, Promoter, SalesSummary } from "@/lib/growth/types";
import { formatMoney, type Currency } from "@/lib/pricing/money";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { lt } from "@/lib/studio/text";
import { EventNav } from "@/components/studio/event-nav";
import { CopyButton } from "@/components/studio/copy-button";
import { Leaderboard } from "@/components/studio/sales-live";
import { Card, Check, Hint, Input, Label, Select } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { createCodeAction, createLinkAction, createPromoterAction, disableCodeAction, markPaidAction, revokeStatsLinkAction, statsLinkAction } from "./actions";

export const metadata = { title: "Promoters" };
export const dynamic = "force-dynamic";

type Search = Promise<Record<string, string | undefined>>;

function codeTerms(c: PromoCode, cur: Currency, locale: string, t: (k: string, v?: Record<string, string | number>) => string): string {
  if (c.kind === "access") return c.shop ? t("accessShop", { shop: c.shop }) : t("accessUnlock", { n: c.unlockProductIds.length });
  if (c.percentBps) return t("percentOff", { pct: (c.percentBps / 100).toLocaleString(locale === "ro" ? "ro-RO" : "en-GB") });
  return t("amountOff", { amount: formatMoney(c.amountMinor ?? 0, cur, locale) });
}

export default async function PromotersPage({ params, searchParams }: { params: Promise<{ id: string }>; searchParams: Search }) {
  const { id } = await params;
  const sp = await searchParams;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const g = await studioTx(s, (c) => loadEventGraph(c, id));
  if (!g) notFound();
  const role = s.active.role;
  const admin = role === "owner" || role === "admin";
  const finance = admin || role === "finance";
  const allowed = finance || role === "staff";
  const sim = !!s.active.is_sample;
  const [list, sum] = allowed
    ? await Promise.all([
        organiserCore<{ promoters: Promoter[]; codes: PromoCode[]; currency: Currency }>("GET", `/v1/organiser/events/${id}/promoters`),
        organiserCore<SalesSummary>("GET", `/v1/organiser/events/${id}/sales-summary${sim ? "?simulated=true" : ""}`),
      ])
    : [null, null];
  const promoters = list?.ok ? list.data.promoters : [];
  const codes = list?.ok ? list.data.codes : [];
  const cur: Currency = list?.ok ? list.data.currency : g.brand.currency;
  const h = await headers();
  const host = h.get("x-forwarded-host") ?? h.get("host") ?? "";
  const proto = h.get("x-forwarded-proto") ?? (host.startsWith("localhost") ? "http" : "https");
  const lang = g.brand.languages.includes("ro") ? "ro" : g.brand.languages[0];
  const shops = g.event.shops ?? [];
  const linkOf = (slug: string, shop?: string) => `${proto}://${host}/s/${g.brand.slug}/${lang}/e/${g.event.slug}${shop ? `/${shop}` : ""}?ref=${slug}`;
  const statsUrl = sp.stats && /^[A-Za-z0-9_-]{22}$/.test(sp.stats) ? `${proto}://${host}/promoter/${sp.stats}` : null;
  const money = (m: number) => formatMoney(m, cur, locale);
  const plain = codes.filter((c) => !c.promoterId);
  return (
    <section className="max-w-4xl space-y-6">
      <EventNav g={g} current="promoters" />
      <p className="text-sm text-muted-foreground">{t("promotersLead")}</p>
      {sp.saved && (
        <p role="status" className="text-sm font-semibold" data-testid="promoters-saved">
          {t(`saved_${["promoter", "code", "link", "paid", "stats", "revoked", "disabled"].includes(sp.saved) ? sp.saved : "promoter"}`)}
        </p>
      )}
      {sp.error && (
        <p role="alert" className="text-sm font-semibold text-destructive" data-testid="promoters-error">
          {t("error", { code: sp.error })}
          {sp.field ? ` (${sp.field})` : ""}
        </p>
      )}
      {statsUrl && (
        <Card>
          <p className="text-sm font-semibold">{t("statsLinkOnce")}</p>
          <p className="text-sm break-all">
            <code data-testid="stats-url">{statsUrl}</code> <CopyButton value={statsUrl} />
          </p>
        </Card>
      )}
      {!allowed && <p role="alert">{t("roleRefused")}</p>}
      {list && !list.ok && <p role="alert">{t("error", { code: list.code })}</p>}
      {allowed && <Leaderboard eventId={id} initial={sum && sum.ok ? sum.data : null} initialSimulated={sim} />}
      <ul className="space-y-3" data-testid="promoter-list">
        {promoters.map((p) => (
          <li key={p.id}>
            <Card>
              <div className="space-y-2" data-testid="promoter" data-promoter={p.id} data-name={p.name}>
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <h2 className="font-semibold break-words">
                    {p.name} <span className="text-sm font-normal text-muted-foreground">· {t(`kind_${p.kind}`)} · {t("commission", { pct: (p.commissionBps / 100).toLocaleString(locale === "ro" ? "ro-RO" : "en-GB") })}</span>
                  </h2>
                  <p className="text-sm tabular-nums" data-testid="promoter-sales">
                    {t("promoterSales", { orders: p.orders, tickets: p.tickets, net: money(p.netMinor) })}
                  </p>
                </div>
                {p.simulatedOrders > 0 && <p className="text-xs text-muted-foreground">{t("promoterSimulated", { orders: p.simulatedOrders, tickets: p.simulatedTickets })}</p>}
                <ul className="space-y-1 text-sm">
                  {p.codes.map((c) => (
                    <li key={c.id} className="flex flex-wrap items-center gap-2" data-testid="promoter-code" data-code={c.code}>
                      <code className="font-semibold">{c.code}</code> {codeTerms(c, cur, locale, t)} · {t("uses", { n: c.uses, max: c.maxUses ?? 0 })}
                      {c.disabled && <span className="text-destructive">{t("disabled")}</span>}
                    </li>
                  ))}
                  {p.links.map((l) => (
                    <li key={l.id} className="flex min-w-0 flex-wrap items-center gap-2" data-testid="promoter-link" data-slug={l.slug}>
                      <code className="break-all" data-testid="link-url">
                        {linkOf(l.slug, l.shop)}
                      </code>
                      <CopyButton value={linkOf(l.slug, l.shop)} />
                    </li>
                  ))}
                </ul>
                {admin && (
                  <form action={createLinkAction.bind(null, id, p.id)} className="flex flex-wrap items-end gap-2" data-testid="link-form">
                    <Label>
                      {t("linkShop")}
                      <Select name="shop" defaultValue="" data-testid="link-shop">
                        <option value="">{t("mainShop")}</option>
                        {shops.map((x) => (
                          <option key={x.slug} value={x.slug}>
                            {lt(x.name, locale) || x.slug}
                          </option>
                        ))}
                      </Select>
                    </Label>
                    <Button type="submit" size="sm" variant="outline" data-testid="add-link">
                      {t("addLink")}
                    </Button>
                  </form>
                )}
                <div className="flex flex-wrap items-center gap-2 border-t pt-2 text-sm" data-testid="payout">
                  <span>
                    {t("owed", { commission: money(p.commissionMinor), paid: money(p.markedPaidMinor) })}:{" "}
                    <strong data-testid="owed">{money(p.owedMinor)}</strong>
                    {p.owedMinor < 0 && <span className="ml-1 text-xs">({t("toRecover")})</span>}
                  </span>
                  {finance && p.owedMinor > 0 && (
                    <form action={markPaidAction.bind(null, id, p.id)}>
                      <Button type="submit" size="sm" variant="outline" data-testid="mark-paid">
                        {t("markPaid")}
                      </Button>
                    </form>
                  )}
                  {admin && (
                    <form action={statsLinkAction.bind(null, id, p.id)}>
                      <Button type="submit" size="sm" variant="outline" data-testid="stats-link">
                        {p.statsLink ? t("newStatsLink") : t("makeStatsLink")}
                      </Button>
                    </form>
                  )}
                  {admin && p.statsLink && (
                    <form action={revokeStatsLinkAction.bind(null, id, p.id)}>
                      <Button type="submit" size="sm" variant="outline" data-testid="revoke-stats">
                        {t("revokeStatsLink")}
                      </Button>
                    </form>
                  )}
                </div>
              </div>
            </Card>
          </li>
        ))}
        {allowed && promoters.length === 0 && <li className="text-sm text-muted-foreground">{t("noPromoters")}</li>}
      </ul>
      {plain.length > 0 && (
        <Card>
          <h2 className="font-semibold">{t("otherCodes")}</h2>
          <ul className="space-y-1 text-sm" data-testid="plain-codes">
            {plain.map((c) => (
              <li key={c.id} className="flex flex-wrap items-center gap-2" data-testid="plain-code" data-code={c.code}>
                <code className="font-semibold">{c.code}</code> {codeTerms(c, cur, locale, t)} · {t("uses", { n: c.uses, max: c.maxUses ?? 0 })}
                {c.disabled ? (
                  <span className="text-destructive">{t("disabled")}</span>
                ) : (
                  admin && (
                    <form action={disableCodeAction.bind(null, id, c.id)}>
                      <Button type="submit" size="sm" variant="outline">
                        {t("disable")}
                      </Button>
                    </form>
                  )
                )}
              </li>
            ))}
          </ul>
        </Card>
      )}
      {admin && (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card>
            <h2 className="font-semibold">{t("addPromoter")}</h2>
            <form action={createPromoterAction.bind(null, id)} className="space-y-3" data-testid="promoter-form">
              <Label>
                {t("name")}
                <Input name="name" required maxLength={80} data-testid="promoter-name" />
              </Label>
              <Label>
                {t("kind")}
                <Select name="kind" defaultValue="influencer" data-testid="promoter-kind">
                  <option value="influencer">{t("kind_influencer")}</option>
                  <option value="promoter">{t("kind_promoter")}</option>
                  <option value="partner">{t("kind_partner")}</option>
                </Select>
              </Label>
              <Label>
                {t("commissionPct")}
                <Input name="commission" inputMode="decimal" defaultValue="10" data-testid="promoter-commission" />
              </Label>
              <Button type="submit" data-testid="promoter-add">
                {t("addPromoter")}
              </Button>
            </form>
          </Card>
          <Card>
            <h2 className="font-semibold">{t("addCode")}</h2>
            <form action={createCodeAction.bind(null, id)} className="space-y-3" data-testid="code-form">
              <Label>
                {t("code")}
                <Input name="code" required minLength={5} maxLength={32} pattern="[A-Za-z0-9][A-Za-z0-9_\-]{4,31}" data-testid="code-code" />
                <Hint>{t("codeHint")}</Hint>
              </Label>
              <Label>
                {t("codeKind")}
                <Select name="kind" defaultValue="discount" data-testid="code-kind">
                  <option value="discount">{t("codeDiscount")}</option>
                  <option value="access">{t("codeAccess")}</option>
                </Select>
              </Label>
              <Label>
                {t("codePromoter")}
                <Select name="promoterId" defaultValue="" data-testid="code-promoter">
                  <option value="">{t("noPromoter")}</option>
                  {promoters.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </Select>
              </Label>
              <div className="grid gap-3 sm:grid-cols-2">
                <Label>
                  {t("off")}
                  <Input name="off" inputMode="decimal" defaultValue="10" data-testid="code-off" />
                </Label>
                <Label>
                  {t("offKind")}
                  <Select name="offKind" defaultValue="percent" data-testid="code-off-kind">
                    <option value="percent">%</option>
                    <option value="amount">{cur}</option>
                  </Select>
                </Label>
              </div>
              <Label>
                {t("maxUses")}
                <Input name="maxUses" type="number" min={1} data-testid="code-max" />
              </Label>
              <Label>
                {t("accessShopField")}
                <Select name="shop" defaultValue="" data-testid="code-shop">
                  <option value="">—</option>
                  {shops.map((x) => (
                    <option key={x.slug} value={x.slug}>
                      {lt(x.name, locale) || x.slug}
                    </option>
                  ))}
                </Select>
              </Label>
              {g.products.some((p) => !p.visible) && (
                <fieldset className="space-y-1">
                  <legend className="text-sm font-medium">{t("unlockLegend")}</legend>
                  {g.products
                    .filter((p) => !p.visible)
                    .map((p) => (
                      <Check key={p.id} name="unlock" value={p.id} label={lt(p.name, locale) || p.id} />
                    ))}
                </fieldset>
              )}
              <Hint>{t("codeRules")}</Hint>
              <Button type="submit" data-testid="code-add">
                {t("addCode")}
              </Button>
            </form>
          </Card>
        </div>
      )}
      <p className="text-xs text-muted-foreground">{t("attributionRule")}</p>
    </section>
  );
}
