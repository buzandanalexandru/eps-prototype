"use client";
// The published shop's ticket grid (design D3.6 to D3.8). The cached page carries the snapshot's
// facts; this island works out the present (price step, sales status, instalments), asks the core
// for live availability through our own origin and runs the ticket picker. Without an answer the
// page still shows every price, with buying paused. The page HTML never holds live stock.
import { useEffect, useMemo, useRef, useState } from "react";
import type { ShopEvent, ShopProduct } from "@/lib/storefront/catalogue";
import { fill, type ShopLabels } from "@/lib/storefront/labels";
import {
  choiceAllHeld,
  addOne,
  blockedReason,
  canContinue,
  checkoutHref,
  choiceSoldOut,
  instanceFor,
  maxFor,
  missingRequirements,
  normaliseSelection,
  parseItems,
  removeOne,
  squadHref,
  statusOf,
  total,
  unitDiscount,
  type Line,
  type PickerCtx,
} from "@/lib/storefront/picker";
import { availabilityFor } from "@/lib/storefront/availability-answer";
import { fromPriceAt, instalmentsAt, priceAt } from "@/lib/storefront/sale-view";
import type { Locale } from "@/lib/storefront/schema";
import { AllInPrice, Money, PriceNotes, money, shopDate } from "./all-in-price";
import { useAvailability, useNow } from "./availability";
import { ResaleOffers, Waitlist } from "./resale-offers";
import { handCode, rememberRef, unlockedProduct, type CodeCheck } from "@/lib/storefront/promo";
import { shopApi } from "./shop-api";
import { sessionSecret } from "./queue-client";
import { useHydrated } from "@/lib/use-hydrated";
import { CART_EVENT, type CartHandOff } from "./concierge";

type Props = { event: ShopEvent; labels: ShopLabels; locale: Locale; base: string; showPerks: boolean };

const card = "rounded-[var(--eps-radius)] border border-[color-mix(in_srgb,var(--eps-on-surface)_15%,transparent)] bg-[color-mix(in_srgb,var(--eps-on-surface)_4%,var(--eps-surface))]";
const btn = "inline-flex min-h-11 items-center justify-center rounded-[var(--eps-radius)] px-5 py-2 text-sm font-semibold";
const stepBtn = "inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-[var(--eps-radius)] border-2 border-[var(--eps-primary)] text-lg font-bold text-[var(--eps-primary)] disabled:cursor-not-allowed disabled:opacity-40";
const select = "min-h-11 rounded-[var(--eps-radius)] border border-[color-mix(in_srgb,var(--eps-on-surface)_30%,transparent)] bg-[var(--eps-surface)] px-2";

const tx = (v: { ro: string; en: string }, l: Locale) => (v[l] || v[l === "ro" ? "en" : "ro"] || "").trim();

/** The event's "from" price, worked out in the browser (it depends on the time and on availability). */
export function FromPrice({ event, labels, locale }: { event: ShopEvent; labels: ShopLabels; locale: Locale }) {
  const now = useNow(event.sale?.renderedAt ?? event.startsAt);
  const load = useAvailability(event.id, event.sale?.version ?? 0);
  const from = fromPriceAt(event, now, availabilityFor(load, event, now)?.products);
  if (!from) return null;
  return (
    <span data-testid="from-price">
      {from.upcoming
        ? fill(labels.upcomingFrom, { price: money(from.allInMinor, event.currency, locale), date: shopDate(from.upcoming, locale, event.timezone) })
        : fill(labels.fromPrice, { price: money(from.allInMinor, event.currency, locale) })}
    </span>
  );
}

/** Step 10: the code field (promo, influencer or access code), checked by the core; the cart then shows the discounted all-in prices. */
function CodeBox({ eventId, labels, applied, onApplied }: { eventId: string; labels: ShopLabels; applied: CodeCheck | null; onApplied: (c: CodeCheck | null) => void }) {
  const input = useRef<HTMLInputElement>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const ready = useHydrated();
  const apply = async () => {
    const code = input.current?.value.trim() ?? "";
    if (!code) return;
    setBusy(true);
    setMsg(labels.codeChecking);
    const r = await shopApi<CodeCheck>("codes/check", { method: "POST", body: { eventId, code }, headers: { "X-EPS-Session": sessionSecret() } });
    setBusy(false);
    if (r.ok) {
      setMsg(null);
      onApplied(r.data);
    } else {
      const key = r.problem.messageKey as keyof ShopLabels;
      setMsg(typeof labels[key] === "string" ? (labels[key] as string) : labels.err_code_invalid);
    }
  };
  if (applied)
    return (
      <div className={`${card} flex flex-wrap items-center justify-between gap-2 p-3 text-sm`} data-testid="code-applied" data-code={applied.code}>
        <span>
          <span className="font-semibold">{fill(applied.kind === "access" ? labels.codeAccessApplied : labels.codeApplied, { code: applied.code })}</span>{" "}
          {applied.kind === "discount" && labels.codeDiscountNote}
        </span>
        <button type="button" className="underline" onClick={() => onApplied(null)} data-testid="code-remove">
          {labels.codeRemove}
        </button>
      </div>
    );
  return (
    <form
      className={`${card} flex flex-wrap items-end gap-2 p-3`}
      onSubmit={(e) => {
        e.preventDefault();
        void apply();
      }}
      data-testid="code-form"
      data-ready={ready ? "1" : undefined}
    >
      <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm">
        <span>{labels.codeLabel}</span>
        <input ref={input} name="code" autoComplete="off" autoCapitalize="characters" maxLength={40} className={`${select} min-w-0`} data-testid="code-input" />
      </label>
      <button type="submit" disabled={busy || !ready} className={`${btn} border-2 border-[var(--eps-primary)] text-[var(--eps-primary)] disabled:opacity-50`} data-testid="code-apply">
        {labels.codeApply}
      </button>
      {msg && (
        <p role="status" className="w-full text-sm font-semibold" data-testid="code-message">
          {msg}
        </p>
      )}
    </form>
  );
}

export function ShopTickets({ event: shown, labels, locale, base, showPerks }: Props) {
  const now = useNow(shown.sale?.renderedAt ?? shown.startsAt);
  const load = useAvailability(shown.id, shown.sale?.version ?? 0);
  const [lines, setLines] = useState<Line[]>([]);
  const [choice, setChoice] = useState<Record<string, { day: string; time: string }>>({});
  const [limitHit, setLimitHit] = useState<string | null>(null);
  // Step 10: a tracked link's ref is kept for the event (7 days, last click wins); a checked code
  // adds its discounts and the hidden products it unlocks.
  const [applied, setApplied] = useState<CodeCheck | null>(null);
  useEffect(() => {
    rememberRef(shown.id, window.location.search);
  }, [shown.id]);
  // Step 11: a cart handed over by the concierge on this page or by an AI assistant's cart link
  // (#cart=<items>, after the link's token was checked). The picker's own rules apply to it; nothing
  // is held until the fan continues.
  const [handOff, setHandOff] = useState<"link" | "expired" | null>(null);
  useEffect(() => {
    if (shown.channel) return;
    const take = (raw: Line[]) => {
      const ls = normaliseSelection(shown, raw);
      setLines(ls);
      setChoice((c) => ({ ...c, ...Object.fromEntries(ls.filter((l) => l.instance).map((l) => [l.productId, { day: l.instance!.slice(0, 10), time: l.instance!.slice(11, 16) }])) }));
    };
    // Read after the first paint (the address is the external system here).
    const timer = setTimeout(() => {
      const m = /^#cart=([^&]*)$/.exec(window.location.hash);
      if (!m) return;
      let items = null;
      try {
        items = m[1] === "expired" ? null : parseItems(decodeURIComponent(m[1]));
      } catch {
        items = null;
      }
      if (items) take(items);
      setHandOff(items ? "link" : "expired");
      history.replaceState(null, "", window.location.pathname + window.location.search);
    }, 0);
    const on = (e: Event) => {
      const d = (e as CustomEvent<CartHandOff>).detail;
      if (d?.eventId === shown.id) take(d.lines);
    };
    window.addEventListener(CART_EVENT, on);
    return () => {
      clearTimeout(timer);
      window.removeEventListener(CART_EVENT, on);
    };
  }, [shown]);
  const event = useMemo<ShopEvent>(() => {
    if (!applied?.unlocked?.length) return shown;
    const extra = applied.unlocked.map((p) => unlockedProduct(shown, p)).filter((p): p is ShopProduct => !!p && !shown.products.some((x) => x.id === p.id));
    return { ...shown, products: [...shown.products, ...extra] };
  }, [shown, applied]);
  const channel = shown.channel ?? null;
  const locked = !!channel?.accessCode && !(applied?.kind === "access" && applied.shop === channel.slug);
  const ctx: PickerCtx = useMemo(() => ({ event, availability: availabilityFor(load, event, now), now, prices: applied?.prices }), [event, load, now, applied]);
  const sum = total(lines, ctx);
  const missing = missingRequirements(lines, event);
  const paused = !ctx.availability;
  // Degraded mode (step 6): the page stays static with its prices; buying waits, honestly.
  const busy = ctx.availability?.degraded === true;
  // Step 8: one ticket product, 2 to 10 of it, on an event with squad buy on (the main shop, without a code: squads get no code).
  const squad = channel || applied ? null : squadHref(base, event, lines);
  const squadSize = lines.reduce((n, l) => n + l.qty, 0);

  const instanceOf = (p: ShopProduct) => {
    const c = choice[p.id];
    return instanceFor(p, c?.day ?? (p.sale?.days.length === 1 ? p.sale.days[0] : null), c?.time ?? null);
  };

  if (locked)
    return (
      <div className="space-y-4" data-testid="shop-tickets" data-availability={load.state} data-locked="yes">
        <p role="status" className={`${card} p-3 text-sm font-semibold`} data-testid="shop-needs-code">
          {labels.shopNeedsCode}
        </p>
        <CodeBox eventId={shown.id} labels={labels} applied={applied} onApplied={setApplied} />
      </div>
    );

  return (
    <div className="space-y-4" data-testid="shop-tickets" data-availability={load.state}>
      {handOff && (
        <p role="status" className={`${card} p-3 text-sm font-semibold`} data-testid="cart-handoff" data-state={handOff}>
          {handOff === "link" ? labels.cartFromLink : labels.cartLinkExpired}
        </p>
      )}
      <CodeBox eventId={shown.id} labels={labels} applied={applied} onApplied={(c) => {
        setApplied(c);
        setLines([]);
      }} />
      {busy && (
        <div role="status" className={`${card} space-y-1 p-3`} data-testid="shop-busy">
          <p className="font-semibold">{labels.busyTitle}</p>
          <p className="text-sm">{labels.busyLead}</p>
        </div>
      )}
      {load.state === "failed" && (
        <p role="status" className={`${card} p-3 text-sm font-semibold`} data-testid="availability-failed">
          {labels.unavailable}
        </p>
      )}
      <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3" data-testid="ticket-grid">
        {event.products.map((p) => {
          const sale = p.sale!;
          const status = statusOf(p, ctx);
          const a = ctx.availability?.products[p.id];
          const price = priceAt(p, now, a);
          const off = Math.min(price.allInMinor, unitDiscount(p, price.stepIndex, ctx));
          const inst = instanceOf(p);
          const qty = lines.filter((l) => l.productId === p.id && l.instance === inst).reduce((n, l) => n + l.qty, 0);
          const allQty = lines.filter((l) => l.productId === p.id).reduce((n, l) => n + l.qty, 0);
          const blocked = blockedReason(lines, p, inst, ctx);
          const opens = a?.opensAt ?? sale.salesFrom;
          const name = tx(p.name, locale);
          const chosenDay = choice[p.id]?.day ?? (sale.days.length === 1 ? sale.days[0] : "");
          return (
            <li key={p.id} className={`${card} flex min-w-0 flex-col gap-3 p-5`} data-testid="ticket-card" data-product={p.id} data-status={status}>
              <h3 className="font-[family-name:var(--eps-font-heading)] text-xl font-semibold break-words">{name}</h3>
              {showPerks && p.perks.length > 0 && (
                <ul className="ml-5 list-disc space-y-1 text-sm">
                  {p.perks.map((k, i) => (
                    <li key={i}>{tx(k, locale)}</li>
                  ))}
                </ul>
              )}
              <div className="mt-auto space-y-2">
                <AllInPrice allInMinor={price.allInMinor - off} fanFeeMinor={price.fanFeeMinor} currency={event.currency} locale={locale} labels={labels} showFee />
                {off > 0 && (
                  <p className="text-sm text-[var(--eps-muted)]" data-testid="price-was">
                    <s>{fill(labels.codeWas, { price: money(price.allInMinor, event.currency, locale) })}</s>
                  </p>
                )}
                <PriceNotes
                  sale={sale}
                  stepIndex={price.stepIndex}
                  instalments={instalmentsAt(sale, price.allInMinor - off, now, event.startsAt, event.timezone)}
                  currency={event.currency}
                  locale={locale}
                  labels={labels}
                  timeZone={event.timezone}
                />
                <p className="text-sm font-semibold" data-testid="ticket-status">
                  {status === "not_yet" && opens
                    ? fill(labels.onSaleFrom, { date: shopDate(opens, locale, event.timezone) })
                    : status === "ended"
                      ? labels.salesEnded
                      : status === "sold_out"
                        ? a?.allHeld
                          ? labels.allHeld
                          : labels.soldOut
                        : a?.remaining !== undefined
                          ? fill(labels.fewLeft, { n: a.remaining })
                          : ""}
                </p>
              </div>
              {sale.choice !== "none" && sale.days.length > 1 && (
                <label className="flex flex-col gap-1 text-sm">
                  <span>{labels.chooseDay}</span>
                  <select
                    className={select}
                    value={choice[p.id]?.day ?? ""}
                    onChange={(e) => setChoice({ ...choice, [p.id]: { day: e.target.value, time: choice[p.id]?.time ?? "" } })}
                    data-testid="choose-day"
                  >
                    <option value="">{labels.choose}</option>
                    {sale.days.map((d) => {
                      const full = sale.choice === "day" && choiceSoldOut(p, d, ctx);
                      return (
                        <option key={d} value={d} disabled={full} data-sold-out={full || undefined}>
                          {shopDate(`${d}T12:00:00Z`, locale, "UTC")}
                          {full ? ` · ${choiceAllHeld(p, d, ctx) ? labels.allHeldChoice : labels.soldOut}` : ""}
                        </option>
                      );
                    })}
                  </select>
                </label>
              )}
              {sale.choice === "slot" && (
                <label className="flex flex-col gap-1 text-sm">
                  <span>{labels.chooseTime}</span>
                  <select
                    className={select}
                    value={choice[p.id]?.time ?? ""}
                    onChange={(e) => setChoice({ ...choice, [p.id]: { day: choice[p.id]?.day ?? "", time: e.target.value } })}
                    data-testid="choose-time"
                  >
                    <option value="">{labels.choose}</option>
                    {sale.slots.map((t) => {
                      const q = chosenDay ? instanceFor(p, chosenDay, t) : null;
                      const full = !!q && choiceSoldOut(p, q, ctx);
                      return (
                        <option key={t} value={t} disabled={full} data-sold-out={full || undefined}>
                          {t}
                          {full ? ` · ${q && choiceAllHeld(p, q, ctx) ? labels.allHeldChoice : labels.soldOut}` : ""}
                        </option>
                      );
                    })}
                  </select>
                </label>
              )}
              {a?.lotteryId && (
                <p className="text-sm" data-testid="lottery-held" data-lottery={a.lotteryId}>
                  <span className="font-semibold">{labels.lotteryShopNote}</span> ·{" "}
                  <a className="underline" href={`${base}/lottery?id=${a.lotteryId}`} data-testid="lottery-link">
                    {labels.lotteryShopRegister}
                  </a>
                </p>
              )}
              {event.sale?.resale && p.type !== "add_on" && (
                <ResaleOffers event={event} product={p} instance={inst} soldOut={status === "sold_out"} labels={labels} locale={locale} base={base} />
              )}
              {status === "sold_out" && event.sale?.resale && p.type !== "add_on" && (
                <Waitlist event={event} product={p} instance={inst} priceMinor={price.allInMinor} labels={labels} locale={locale} />
              )}
              <div className="flex items-center gap-3">
                <button type="button" className={stepBtn} aria-label={fill(labels.removeOne, { product: name })} disabled={qty === 0} onClick={() => setLines(removeOne(lines, p.id, inst))} data-testid="minus">
                  −
                </button>
                <output className="min-w-8 text-center text-lg font-semibold" aria-label={labels.quantity} data-testid="qty">
                  {qty}
                </output>
                <button
                  type="button"
                  className={stepBtn}
                  aria-label={fill(labels.addOne, { product: name })}
                  disabled={paused || !!a?.lotteryId || (blocked !== null && blocked !== "limit" && blocked !== "account_limit")}
                  onClick={() => {
                    if (blocked === "limit" || blocked === "account_limit") setLimitHit(p.id);
                    else {
                      setLimitHit(null);
                      setLines(addOne(lines, p, inst, ctx));
                    }
                  }}
                  data-testid="plus"
                >
                  +
                </button>
              </div>
              {limitHit === p.id && (
                <p role="status" className="text-sm font-semibold" data-testid="limit">
                  {fill(labels.limitReached, { n: blocked === "account_limit" && event.sale?.maxPerAccount ? event.sale.maxPerAccount : Math.min(maxFor(p, ctx), Math.max(allQty, 0) || maxFor(p, ctx)) })}
                </p>
              )}
            </li>
          );
        })}
      </ul>
      <div className={`${card} sticky bottom-2 flex flex-wrap items-center justify-between gap-3 p-4`} data-testid="picker-summary">
        <div className="min-w-0">
          <p className="text-sm text-[var(--eps-muted)]">{labels.total}</p>
          <p className="text-xl font-bold">
            <Money minor={sum} currency={event.currency} locale={locale} testId="picker-total" />
          </p>
          {missing.map((m) => (
            <p key={m.id} className="text-sm font-semibold" data-testid="needs-ticket">
              {fill(labels.needsTicket, { product: tx(m.name, locale), event: tx(event.name, locale) })}
            </p>
          ))}
          {load.state === "loading" && <p className="text-xs text-[var(--eps-muted)]">{labels.checking}</p>}
        </div>
        {!busy && canContinue(lines, ctx) ? (
          <div className="flex flex-wrap items-center gap-2">
            {squad && (
              <a href={squad} className={`${btn} border-2 border-[var(--eps-primary)] text-[var(--eps-primary)]`} data-testid="squad-buy" title={fill(labels.squadBuyHint, { n: squadSize })}>
                {labels.squadBuy}
              </a>
            )}
            <a href={checkoutHref(base, event, lines, { shop: channel?.slug })} onClick={() => handCode(event.id, applied?.code ?? null)} className={`${btn} bg-[var(--eps-primary)] text-[var(--eps-on-primary)]`} data-testid="continue">
              {labels.continue}
            </a>
          </div>
        ) : (
          <button type="button" disabled className={`${btn} cursor-not-allowed bg-[var(--eps-primary)] text-[var(--eps-on-primary)] opacity-50`} data-testid="continue">
            {labels.continue}
          </button>
        )}
      </div>
    </div>
  );
}
