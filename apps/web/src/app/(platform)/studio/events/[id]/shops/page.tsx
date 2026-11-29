// Studio's Shops screen (step 10, B11 Thin): an event's extra shops (VIP, presale, a partner such
// as a marketplace channel), each with its own path, names, a subset of the event's visible
// products and an optional access code. All shops draw on the same pools; they go live with the
// next publish of the brand's shop (they are part of the sale snapshot).
import Link from "next/link";
import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { loadEventGraph } from "@/lib/catalogue/domain";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { lt } from "@/lib/studio/text";
import { EventNav } from "@/components/studio/event-nav";
import { ActionForm, FieldError } from "@/components/studio/action-form";
import { CopyButton } from "@/components/studio/copy-button";
import { Card, Check, Hint, Input, Label } from "@/components/ui/field";
import { addShopAction, removeShopAction } from "../../../actions";

export const metadata = { title: "Shops" };
export const dynamic = "force-dynamic";

export default async function ShopsPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const g = await studioTx(s, (c) => loadEventGraph(c, id));
  if (!g) notFound();
  const ev = g.event;
  const admin = s.active.role === "owner" || s.active.role === "admin";
  const visible = g.products.filter((p) => p.visible);
  const shops = ev.shops ?? [];
  const lang = g.brand.languages.includes("ro") ? "ro" : g.brand.languages[0];
  const path = (slug: string) => `/s/${g.brand.slug}/${lang}/e/${ev.slug}/${slug}`;
  return (
    <section className="max-w-3xl space-y-6">
      <EventNav g={g} current="shops" />
      <p className="text-sm text-muted-foreground">{t("shopsLead")}</p>
      <Card>
        <h2 className="font-semibold">{t("mainShop")}</h2>
        <p className="text-sm break-all" data-testid="main-shop-path">
          /s/{g.brand.slug}/{lang}/e/{ev.slug}
        </p>
        <Hint>{t("mainShopHint")}</Hint>
      </Card>
      <ul className="space-y-3" data-testid="shop-list">
        {shops.map((sh) => (
          <li key={sh.slug}>
            <Card>
              <div className="flex flex-wrap items-start justify-between gap-2" data-testid="shop-row" data-shop={sh.slug}>
                <div className="min-w-0 space-y-1">
                  <h2 className="font-semibold break-words">{lt(sh.name, locale) || sh.slug}</h2>
                  <p className="text-sm break-all">
                    <code data-testid="shop-path">{path(sh.slug)}</code> <CopyButton value={path(sh.slug)} />
                  </p>
                  <p className="text-sm">
                    {sh.accessCode ? t("shopAccessProducts") : `${t("shopProducts", { n: sh.productIds.length })}: `}
                    {sh.productIds
                      .map((pid) => g.products.find((p) => p.id === pid))
                      .filter(Boolean)
                      .map((p) => lt(p!.name, locale))
                      .join(", ")}
                  </p>
                  {sh.accessCode && (
                    <p className="text-sm font-semibold" data-testid="shop-access">
                      {t("shopAccessOnly")}
                    </p>
                  )}
                </div>
                {admin && (
                  <ActionForm action={removeShopAction.bind(null, ev.id, sh.slug)} submit={t("remove")} variant="outline" testId="shop-remove">
                    {null}
                  </ActionForm>
                )}
              </div>
            </Card>
          </li>
        ))}
        {shops.length === 0 && <li className="text-sm text-muted-foreground">{t("noShops")}</li>}
      </ul>
      {admin && (
        <Card>
          <h2 className="font-semibold">{t("addShop")}</h2>
          <ActionForm action={addShopAction.bind(null, ev.id)} submit={t("addShop")} testId="shop-form">
            <div className="grid gap-3 sm:grid-cols-3">
              <Label>
                {t("shopSlug")}
                <Input name="shopSlug" required pattern="[a-z0-9][a-z0-9-]{0,39}" placeholder="vip" data-testid="shop-slug" />
                <FieldError name="slug" />
              </Label>
              <Label>
                {t("shopNameRo")}
                <Input name="shopNameRo" required maxLength={80} data-testid="shop-name-ro" />
              </Label>
              <Label>
                {t("shopNameEn")}
                <Input name="shopNameEn" maxLength={80} data-testid="shop-name-en" />
              </Label>
            </div>
            <fieldset className="space-y-1">
              <legend className="text-sm font-medium">{t("shopProductsLegend")}</legend>
              <Hint>{t("shopProductsHint")}</Hint>
              {visible.map((p) => (
                <Check key={p.id} name="shopProducts" value={p.id} label={lt(p.name, locale) || p.id} data-testid="shop-product" data-product={p.id} />
              ))}
              <FieldError name="productIds" />
            </fieldset>
            <Check name="shopAccessCode" label={t("shopAccessCode")} data-testid="shop-access-code" />
            <Hint>{t("shopAccessHint")}</Hint>
          </ActionForm>
        </Card>
      )}
      <p className="text-sm">
        {t("shopsPublish")}{" "}
        <Link href="/studio/builder" className="text-primary hover:underline">
          {t("toBuilder")}
        </Link>
      </p>
    </section>
  );
}
