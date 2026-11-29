"use client";
// The lottery page (step 9, E9, design D7 and D8): the window, what registering means, the draw's
// commitment; registration (signed in, once per person); after the draw, the winner's single-use
// code and "Buy with my code" (the normal checkout), or that they were not drawn; and the published
// seed with the order anyone can recompute.
import { useCallback, useEffect, useState } from "react";
import { fill, type ShopLabels } from "@/lib/storefront/labels";
import type { Locale } from "@/lib/storefront/schema";
import type { components } from "@/lib/core/schema";
import { shopDate } from "./all-in-price";
import { newKey, shopApi } from "./shop-api";

type L = components["schemas"]["Lottery"];

const card = "space-y-2 rounded-[var(--eps-radius)] border border-[color-mix(in_srgb,var(--eps-on-surface)_15%,transparent)] p-4";
const btn = "inline-flex min-h-11 items-center justify-center rounded-[var(--eps-radius)] bg-[var(--eps-primary)] px-5 py-2 text-sm font-semibold text-[var(--eps-on-primary)] disabled:opacity-50";

export function Lottery({ labels, locale, base }: { labels: ShopLabels; locale: Locale; base: string }) {
  const [id, setId] = useState<string | null>(null);
  const [l, setL] = useState<L | null | undefined>(undefined);
  const [qty, setQty] = useState(1);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<string | null>(null);
  useEffect(() => {
    const t = setTimeout(() => {
      const v = new URLSearchParams(window.location.search).get("id");
      setId(v && /^[0-9a-f-]{36}$/.test(v) ? v : "");
    }, 0);
    return () => clearTimeout(t);
  }, []);
  const load = useCallback(async () => {
    if (!id) return;
    const a = await shopApi<L>(`lotteries/${id}`);
    setL(a.ok ? a.data : null);
  }, [id]);
  useEffect(() => {
    if (id === "") {
      const t = setTimeout(() => setL(null), 0);
      return () => clearTimeout(t);
    }
    const t = setTimeout(() => void load(), 0);
    return () => clearTimeout(t);
  }, [id, load]);
  const tx = (v: { ro: string; en: string }) => v[locale] || v.en;
  if (l === undefined) return <p data-testid="lottery-loading">{labels.checking}</p>;
  if (l === null)
    return (
      <p role="alert" data-testid="lottery-missing">
        {labels.lotteryNotFound}
      </p>
    );
  const tz = "Europe/Bucharest";
  const mine = l.mine;
  const signIn = `/sign-in?next=${encodeURIComponent(`${base}/lottery?id=${l.id}`)}`;
  return (
    <div className="mx-auto max-w-2xl space-y-4" data-testid="lottery" data-state={l.state}>
      <header className="space-y-1">
        <p className="text-sm uppercase tracking-wide">{labels.lotteryTitle}</p>
        <h1 className="font-[family-name:var(--eps-font-heading)] text-2xl font-bold break-words">{l.name}</h1>
        <p className="break-words">
          {tx(l.eventName)} · {tx(l.productName)}
        </p>
      </header>
      <div className={card}>
        <p className="text-sm">{labels.lotteryLead}</p>
        <p className="text-sm" data-testid="lottery-window">
          {fill(labels.lotteryWindow, { from: shopDate(l.opensAt, locale, tz), to: shopDate(l.closesAt, locale, tz) })}
        </p>
        <p className="text-sm">{fill(labels.lotteryTickets, { n: l.tickets, max: l.maxPerPerson })}</p>
        <p className="text-xs break-all" data-testid="lottery-commitment">
          {fill(labels.lotteryCommitment, { hash: l.commitment })}
        </p>
        {l.seed && (
          <p className="text-xs break-all" data-testid="lottery-seed">
            {fill(labels.lotterySeed, { seed: l.seed })}{" "}
            <a className="underline" href={`/api/shop/lotteries/${l.id}/order`}>
              {labels.lotteryVerify}
            </a>
          </p>
        )}
      </div>
      <div className={card} data-testid="lottery-me">
        {l.state === "upcoming" && <p>{labels.lotteryUpcoming}</p>}
        {l.state === "ended" && <p>{labels.lotteryEnded}</p>}
        {l.state === "closed" && <p>{mine ? fill(labels.lotteryRegistered, { n: mine.qty }) : labels.lotteryClosed}</p>}
        {l.state === "open" &&
          (mine ? (
            <p data-testid="lottery-registered">{fill(labels.lotteryRegistered, { n: mine.qty })}</p>
          ) : (
            <form
              className="flex flex-wrap items-end gap-3"
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                setMsg(null);
                const a = await shopApi<L>(`lotteries/${l.id}/register`, { method: "POST", body: { qty } });
                setBusy(false);
                if (a.ok) setL(a.data);
                // eslint-disable-next-line @next/next/no-location-assign-relative-destination
                else if (a.status === 401 || a.problem.code === "EPS-SIGN-IN") window.location.assign(signIn);
                else setMsg(a.problem.code === "EPS-LOTTERY-REGISTERED" ? labels.lotteryAlready : a.problem.code === "EPS-LOTTERY-VERIFIED-EMAIL" ? labels.lotteryNeedsEmail : `${labels.errorCode}: ${a.problem.code}`);
              }}
            >
              <label className="flex flex-col gap-1 text-sm">
                <span>{labels.lotteryQty}</span>
                <select className="min-h-11 rounded-[var(--eps-radius)] border px-2" value={qty} onChange={(e) => setQty(Number(e.target.value))} data-testid="lottery-qty">
                  {Array.from({ length: l.maxPerPerson }, (_, i) => i + 1).map((n) => (
                    <option key={n} value={n}>
                      {n}
                    </option>
                  ))}
                </select>
              </label>
              <button type="submit" className={btn} disabled={busy} data-testid="lottery-register">
                {labels.lotteryRegister}
              </button>
              <a className="text-sm underline" href={signIn}>
                {labels.lotterySignIn}
              </a>
            </form>
          ))}
        {l.state === "drawn" && mine && (
          <div className="space-y-2" data-testid="lottery-result" data-won={mine.won ? "yes" : "no"}>
            {mine.won ? (
              mine.codeUsed ? (
                <p>{labels.lotteryUsed}</p>
              ) : mine.code ? (
                <>
                  <p className="font-semibold">{fill(labels.lotteryWon, { n: mine.qty, date: mine.codeExpiresAt ? shopDate(mine.codeExpiresAt, locale, tz) : "" })}</p>
                  <p className="text-sm">
                    {labels.lotteryCode}:{" "}
                    <code className="tracking-wider" data-testid="lottery-code">
                      {mine.code}
                    </code>
                  </p>
                  <button
                    type="button"
                    className={btn}
                    disabled={busy}
                    data-testid="lottery-buy"
                    onClick={async () => {
                      setBusy(true);
                      setMsg(null);
                      const a = await shopApi<{ orderId: string }>(`lotteries/${l.id}/buy`, { method: "POST", key: newKey(), body: { code: mine.code, qty: mine.qty, locale } });
                      if (a.ok) {
                        // eslint-disable-next-line @next/next/no-location-assign-relative-destination
                        window.location.assign(`${base}/checkout?order=${a.data.orderId}`);
                        return;
                      }
                      setBusy(false);
                      setMsg(`${labels.errorCode}: ${a.problem.code}`);
                    }}
                  >
                    {labels.lotteryBuy}
                  </button>
                </>
              ) : (
                <p>{labels.lotteryExpired}</p>
              )
            ) : (
              <p data-testid="lottery-lost">{labels.lotteryLost}</p>
            )}
          </div>
        )}
        {msg && (
          <p role="alert" className="text-sm font-semibold" data-testid="lottery-error">
            {msg}
          </p>
        )}
      </div>
    </div>
  );
}
