// Studio's lotteries of an event (step 9, E9): create one (a product, the registration window, the
// tickets and the maximum per person), see its published commitment and registrations, draw once,
// give unused codes to the next registrants, end it, and open its public page.
import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { loadEventGraph } from "@/lib/catalogue/domain";
import { toLocalInput } from "@/lib/catalogue/time";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { components } from "@/lib/core/schema";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { lt } from "@/lib/studio/text";
import { EventNav } from "@/components/studio/event-nav";
import { RetryRefresh } from "@/components/studio/retry-refresh";
import { Button } from "@/components/ui/button";
import { Card, Hint, Input, Label, Select } from "@/components/ui/field";
import { createLotteryAction, drawLotteryAction, drawNextLotteryAction, endLotteryAction } from "./actions";

export const metadata = { title: "Lottery" };
export const dynamic = "force-dynamic";

type L = components["schemas"]["Lottery"];

export default async function LotteryPage({ params, searchParams }: { params: Promise<{ id: string }>; searchParams: Promise<Record<string, string | undefined>> }) {
  const { id } = await params;
  const sp = await searchParams;
  const s = await requireStudio();
  const g = await studioTx(s, (c) => loadEventGraph(c, id));
  if (!g) notFound();
  const t = await getTranslations("lottery");
  const locale = await getLocale();
  const tz = g.event.timezone;
  const r = await organiserCore<{ lotteries: L[] }>("GET", `/v1/organiser/events/${id}/lotteries`);
  const fmt = (iso?: string | null) => (iso ? new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { dateStyle: "medium", timeStyle: "short", timeZone: tz }).format(new Date(iso)) : "—");
  const now = new Date();
  const products = g.products.filter((p) => p.type !== "add_on");
  return (
    <section className="space-y-4">
      <EventNav g={g} current="lottery" />
      <Hint>{t("lead")}</Hint>
      {sp.error && (
        <p role="alert" className="rounded-md border border-destructive p-3 text-sm" data-testid="lottery-error">
          {t("error", { code: sp.error })}
        </p>
      )}
      {sp.added && (
        <p role="status" className="text-sm" data-testid="lottery-added">
          {t("added", { n: sp.added })}
        </p>
      )}
      {g.event.status !== "published" ? (
        <p className="text-sm">{t("publishFirst")}</p>
      ) : (
        <Card>
          <h2 className="font-semibold">{t("create")}</h2>
          <form action={createLotteryAction.bind(null, id, tz)} className="grid gap-3 sm:grid-cols-2" data-testid="lottery-create">
            <Label>
              {t("name")}
              <Input name="name" required maxLength={80} defaultValue={t("defaultName")} />
            </Label>
            <Label>
              {t("product")}
              <Select name="productId">
                {products.map((p) => (
                  <option key={p.id} value={p.id}>
                    {lt(p.name, locale) || p.id}
                  </option>
                ))}
              </Select>
            </Label>
            <Label>
              {t("opensAt")}
              <Input type="datetime-local" name="opensAt" required defaultValue={toLocalInput(now, tz)} />
            </Label>
            <Label>
              {t("closesAt")}
              <Input type="datetime-local" name="closesAt" required defaultValue={toLocalInput(new Date(now.getTime() + 7 * 86_400_000), tz)} />
            </Label>
            <Label>
              {t("tickets")}
              <Input name="tickets" inputMode="numeric" defaultValue="100" />
            </Label>
            <Label>
              {t("maxPerPerson")}
              <Input name="maxPerPerson" inputMode="numeric" defaultValue="2" />
            </Label>
            <Label>
              {t("purchaseHours")}
              <Input name="purchaseHours" inputMode="numeric" defaultValue="48" />
            </Label>
            <div className="sm:col-span-2">
              <Button type="submit">{t("createButton")}</Button>
            </div>
          </form>
        </Card>
      )}
      {!r.ok ? (
        <p role="alert" data-testid="lottery-unreachable">
          {t("unreachable")}
          <RetryRefresh />
        </p>
      ) : (
        <ul className="space-y-3" data-testid="lotteries">
          {r.data.lotteries.length === 0 && <li className="text-sm text-muted-foreground">{t("none")}</li>}
          {r.data.lotteries.map((l) => (
            <li key={l.id}>
              <Card>
                <div className="flex flex-wrap items-baseline justify-between gap-2" data-testid="lottery-row" data-state={l.state}>
                  <h3 className="font-semibold break-words">{l.name}</h3>
                  <span className="text-sm font-semibold">{t(`state_${l.state}` as "state_open")}</span>
                </div>
                <p className="text-sm">
                  {lt(l.productName, locale)} · {t("window", { from: fmt(l.opensAt), to: fmt(l.closesAt) })}
                </p>
                <p className="text-sm">{t("counts", { tickets: l.tickets, max: l.maxPerPerson, registrations: l.registrations })}</p>
                <p className="text-xs break-all">{t("commitment", { hash: l.commitment })}</p>
                {l.registrationsHash ? (
                  <p className="text-xs break-all" data-testid="lottery-sealed">
                    {t("sealed", { hash: l.registrationsHash })}
                  </p>
                ) : (
                  l.state === "closed" && <p className="text-xs">{t("sealing")}</p>
                )}
                {l.seed && <p className="text-xs break-all">{t("seed", { seed: l.seed, winners: l.winners ?? 0 })}</p>}
                {l.state === "drawn" && (
                  <p className="text-sm" data-testid="lottery-codes">
                    {t("codes", { redeemed: l.redeemed, expired: l.expired })}
                  </p>
                )}
                {l.state === "drawn" && l.expired > 0 && (
                  <p className="text-sm font-semibold" data-testid="lottery-draw-next-useful">
                    {t("drawNextUseful")}
                  </p>
                )}
                <div className="flex flex-wrap gap-2 pt-2">
                  {g.brand.slug && (
                    <a className="text-sm font-semibold underline" href={`/s/${g.brand.slug}/${locale === "en" ? "en" : "ro"}/lottery?id=${l.id}`} data-testid="lottery-open-page">
                      {t("openPage")}
                    </a>
                  )}
                  {l.state === "closed" && (
                    <form action={drawLotteryAction.bind(null, id, l.id)}>
                      <Button type="submit" data-testid="lottery-draw">
                        {t("draw")}
                      </Button>
                    </form>
                  )}
                  {l.state === "drawn" && (
                    <form action={drawNextLotteryAction.bind(null, id, l.id)}>
                      <Button type="submit" variant="outline" data-testid="lottery-draw-next">
                        {t("drawNext")}
                      </Button>
                    </form>
                  )}
                  {l.state !== "ended" && (
                    <form action={endLotteryAction.bind(null, id, l.id)}>
                      <Button type="submit" variant="outline" data-testid="lottery-end">
                        {t("end")}
                      </Button>
                    </form>
                  )}
                </div>
              </Card>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
