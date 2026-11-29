"use client";
// Step 9 on a sold-out product: the official face-value resale tickets on offer (each with its
// face value next to the price; buying holds it as a resale order paid on the normal checkout) and
// the waitlist that fills itself (a simulated pre-authorisation; a returned ticket is bought for
// the first fan in line, never above what they authorised, never after their window).
import { useCallback, useEffect, useState } from "react";
import type { ShopEvent, ShopProduct } from "@/lib/storefront/catalogue";
import { fill, type ShopLabels } from "@/lib/storefront/labels";
import type { Locale } from "@/lib/storefront/schema";
import { money, shopDateTime } from "./all-in-price";
import { problemText } from "./lottery";
import { shopApi } from "./shop-api";

export type ResaleListing = { id: string; productId: string; instance?: string; priceMinor: number; faceMinor: number };
type Entry = { id: string; state: string; position: number; authorisedMinor: number; currency: string; windowEndsAt: string; reason?: string; ticketId?: string };

const btn = "inline-flex min-h-11 items-center justify-center rounded-[var(--eps-radius)] px-4 py-2 text-sm font-semibold disabled:opacity-50";

// One fetch per event at a time (several product cards share it). A card refreshes only while its
// product is sold out or has resale tickets (review 18), every 15 seconds at first and backing off
// to 60 while nothing changes; a second look 4 seconds after the first covers the CDN's copy.
const inflight = new Map<string, Promise<ResaleListing[]>>();
export function resaleListings(eventId: string): Promise<ResaleListing[]> {
  let p = inflight.get(eventId);
  if (!p) {
    p = fetch(`/api/public/events/${eventId}/resale`, { cache: "no-store" })
      .then((r) => (r.ok ? r.json() : { listings: [] }))
      .then((j: { listings?: ResaleListing[] }) => j.listings ?? [])
      .catch(() => [] as ResaleListing[])
      .finally(() => setTimeout(() => inflight.delete(eventId), 1000));
    inflight.set(eventId, p);
  }
  return p;
}

function signInHref() {
  return `/sign-in?next=${encodeURIComponent(window.location.pathname + window.location.search)}`;
}

export function ResaleOffers({ event, product, instance, soldOut, labels, locale, base }: { event: ShopEvent; product: ShopProduct; instance: string | null; soldOut: boolean; labels: ShopLabels; locale: Locale; base: string }) {
  const [listings, setListings] = useState<ResaleListing[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let delay = 15_000;
    let last = "";
    const relevant = (l: ResaleListing[]) => l.filter((x) => x.productId === product.id && (!instance || !x.instance || x.instance === instance));
    const load = async (n: number) => {
      if (!live) return;
      if (document.visibilityState === "visible") {
        const l = await resaleListings(event.id);
        if (!live) return;
        setListings(l);
        const mine = relevant(l);
        const key = mine.map((x) => x.id).join(",");
        delay = key !== last ? 15_000 : Math.min(60_000, delay * 2);
        last = key;
        // Keep looking only while it matters to this card.
        if (n > 1 && !soldOut && mine.length === 0) return;
      }
      timer = setTimeout(() => void load(n + 1), n === 0 ? 4_000 : delay);
    };
    timer = setTimeout(() => void load(0), 0);
    return () => {
      live = false;
      if (timer) clearTimeout(timer);
    };
  }, [event.id, product.id, instance, soldOut]);
  const mine = (listings ?? []).filter((l) => l.productId === product.id && (!instance || !l.instance || l.instance === instance));
  // A product still on sale shows resale tickets only when there are some; a sold-out one says so.
  if (!soldOut && mine.length === 0) return null;
  return (
    <div className="space-y-2 border-t pt-3" data-testid="resale-section" data-product={product.id}>
      <p className="text-sm font-semibold">{labels.resaleTitle}</p>
      <p className="text-xs">{labels.resaleLead}</p>
      {listings === null ? (
        <p className="text-xs">{labels.checking}</p>
      ) : mine.length === 0 ? (
        <p className="text-xs" data-testid="resale-none">
          {labels.resaleNone}
        </p>
      ) : (
        <ul className="space-y-2">
          {mine.slice(0, 10).map((l) => (
            <li key={l.id} className="flex flex-wrap items-center justify-between gap-2" data-testid="resale-listing" data-listing={l.id}>
              <span>
                <span className="font-semibold" data-testid="resale-price">
                  {money(l.priceMinor, event.currency, locale)}
                </span>{" "}
                <span className="text-xs" data-testid="resale-face">
                  {fill(labels.faceValue, { price: money(l.faceMinor, event.currency, locale) })}
                </span>
              </span>
              <button
                type="button"
                disabled={busy}
                className={`${btn} bg-[var(--eps-primary)] text-[var(--eps-on-primary)]`}
                data-testid="resale-buy"
                onClick={async () => {
                  setBusy(true);
                  setError(null);
                  const a = await shopApi<{ orderId: string }>(`resale/${l.id}/hold`, { method: "POST", body: { eventId: event.id, locale } });
                  if (a.ok) {
                    // eslint-disable-next-line @next/next/no-location-assign-relative-destination
                    window.location.assign(`${base}/checkout?order=${a.data.orderId}`);
                    return;
                  }
                  setBusy(false);
                   
                  if (a.status === 401 || a.problem.code === "EPS-SIGN-IN") window.location.assign(signInHref());
                  else setError(a.problem.code);
                }}
              >
                {labels.resaleBuy}
              </button>
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className="text-sm font-semibold" data-testid="resale-buy-error">
          {error === "EPS-RESALE-OWN" ? labels.resaleOwn : problemText(error, labels)}
        </p>
      )}
    </div>
  );
}

export function Waitlist({ event, product, instance, priceMinor, labels, locale }: { event: ShopEvent; product: ShopProduct; instance: string | null; priceMinor: number; labels: ShopLabels; locale: Locale }) {
  const [entry, setEntry] = useState<Entry | null | undefined>(undefined);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const q = `eventId=${event.id}&productId=${product.id}${instance && instance.includes("@") ? `&instance=${encodeURIComponent(instance.split("@")[1])}` : ""}`;
  const load = useCallback(async () => {
    const a = await shopApi<{ entry: Entry | null }>(`waitlist?${q}`);
    setEntry(a.ok ? a.data.entry : null);
  }, [q]);
  useEffect(() => {
    const t = setTimeout(() => void load(), 0);
    return () => clearTimeout(t);
  }, [load]);
  const active = entry && (entry.state === "waiting" || entry.state === "allocating");
  // Review 14: while the fan waits (or a ticket is being given), the panel refreshes every 20 s.
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 20_000);
    return () => clearInterval(t);
  }, [active, load]);
  // The window a fan agrees to: a week, never past resale's close.
  const [windowEnd] = useState(() => {
    const week = Date.now() + 7 * 24 * 3600_000;
    const close = event.sale?.resale?.closesAt ? Date.parse(event.sale.resale.closesAt) : NaN;
    return new Date(Number.isFinite(close) && close < week ? close : week).toISOString();
  });
  const join = async (outcome: "approve" | "decline") => {
    setBusy(true);
    setError(null);
    const body: Record<string, string> = { eventId: event.id, productId: product.id, outcome };
    if (instance && instance.includes("@")) body.instance = instance.split("@")[1];
    const a = await shopApi<{ entry: Entry }>("waitlist", { method: "POST", body });
    setBusy(false);
    if (a.ok) {
      setEntry(a.data.entry);
      setOpen(false);
     
    } else if (a.status === 401 || a.problem.code === "EPS-SIGN-IN") window.location.assign(signInHref());
    else setError(a.problem.code);
  };
  return (
    <div className="space-y-2 border-t pt-3" data-testid="waitlist" data-state={entry?.state ?? "none"}>
      <p className="text-sm font-semibold">{labels.waitlistTitle}</p>
      {active ? (
        <>
          <p className="text-sm" data-testid="waitlist-position">
            {entry!.state === "allocating" ? labels.waitlistAllocating : fill(labels.waitlistPosition, { n: entry!.position })}
          </p>
          <p className="text-xs" data-testid="waitlist-held">
            {fill(labels.waitlistHeld, { amount: money(entry!.authorisedMinor, event.currency, locale), date: shopDateTime(entry!.windowEndsAt, locale, event.timezone) })}
          </p>
          {entry!.state === "waiting" && (
            <button
              type="button"
              disabled={busy}
              className={`${btn} border-2 border-[var(--eps-primary)] text-[var(--eps-primary)]`}
              data-testid="waitlist-leave"
              onClick={async () => {
                setBusy(true);
                const a = await shopApi<{ entry: Entry }>(`waitlist/${entry!.id}/leave`, { method: "POST", body: { eventId: event.id } });
                setBusy(false);
                if (a.ok) setEntry(a.data.entry);
                else setError(a.problem.code);
              }}
            >
              {labels.waitlistLeave}
            </button>
          )}
        </>
      ) : entry && entry.state === "allocated" ? (
        <p className="text-sm font-semibold" data-testid="waitlist-allocated">
          {labels.waitlistAllocated}
        </p>
      ) : (
        <>
          {entry && entry.state === "failed" && (
            <p className="text-sm" data-testid="waitlist-failed">
              {labels.waitlistFailed}
            </p>
          )}
          {!open ? (
            <button type="button" className={`${btn} border-2 border-[var(--eps-primary)] text-[var(--eps-primary)]`} onClick={() => setOpen(true)} data-testid="waitlist-join">
              {labels.waitlistJoin}
            </button>
          ) : (
            <div className="space-y-2" data-testid="waitlist-consent">
              <p className="text-xs" data-testid="waitlist-terms">
                {fill(labels.waitlistConsent, { amount: money(priceMinor, event.currency, locale), date: shopDateTime(windowEnd, locale, event.timezone) })}
              </p>
              <p className="text-xs font-semibold">{labels.simulatedCard}</p>
              <div className="flex flex-wrap gap-2">
                <button type="button" disabled={busy} className={`${btn} bg-[var(--eps-primary)] text-[var(--eps-on-primary)]`} onClick={() => void join("approve")} data-testid="waitlist-approve">
                  {labels.waitlistApprove}
                </button>
                <button type="button" disabled={busy} className={`${btn} border`} onClick={() => void join("decline")} data-testid="waitlist-decline">
                  {labels.waitlistDecline}
                </button>
              </div>
            </div>
          )}
        </>
      )}
      {error && (
        <p role="alert" className="text-sm font-semibold" data-testid="waitlist-error">
          {error === "EPS-WAITLIST-AUTH-DECLINED" ? labels.waitlistDeclined : error === "EPS-WAITLIST-NOT-SOLD-OUT" ? labels.waitlistNotSoldOut : problemText(error, labels)}
        </p>
      )}
    </div>
  );
}
