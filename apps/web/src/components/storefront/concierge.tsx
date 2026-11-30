"use client";
// The fan concierge panel (step 11, H2 Thin) on a published event page: a request in the fan's words
// to a suggested cart, labelled as an AI suggestion. The suggestion lives only in this page's state
// (no stored history); "Add to cart" hands its lines to the normal ticket picker on the same page,
// which applies its usual rules, and checkout follows the usual hold, queue and payment path.
import { useState } from "react";
import { fill, tickets, type ShopLabels } from "@/lib/storefront/labels";
import type { Currency } from "@/lib/pricing/money";
import { money as shopMoney } from "./all-in-price";
import type { Locale } from "@/lib/storefront/schema";
import { useHydrated } from "@/lib/use-hydrated";
import type { ConciergeSuggestion } from "@/lib/ai/concierge";

export const CART_EVENT = "eps:cart";
export type CartHandOff = { eventId: string; lines: { productId: string; instance: string | null; qty: number }[]; source: "concierge" | "link" };

const card = "rounded-[var(--eps-radius)] border border-[color-mix(in_oklab,var(--eps-on-surface)_20%,transparent)]";

export function ConciergePanel({ brand, eventId, locale, labels }: { brand: string; eventId: string; locale: Locale; labels: ShopLabels }) {
  const hydrated = useHydrated();
  const [busy, setBusy] = useState(false);
  const [out, setOut] = useState<{ status: string; demo?: boolean; suggestion?: ConciergeSuggestion } | null>(null);
  const [added, setAdded] = useState(false);
  const money = (m: number, c: string) => shopMoney(m, c as Currency, locale);
  const tx = (n: { ro: string; en: string } | null) => (n ? n[locale] || n.ro || n.en : "");

  async function ask(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const message = String(new FormData(e.currentTarget).get("message") ?? "").trim();
    if (!message) return;
    setBusy(true);
    setAdded(false);
    try {
      const res = await fetch("/api/concierge", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ brand, locale, eventId, message }) });
      const b = (await res.json().catch(() => ({}))) as { status?: string; code?: string; demo?: boolean; suggestion?: ConciergeSuggestion };
      setOut(res.ok ? { status: b.status ?? "no_suggestion", demo: b.demo, suggestion: b.suggestion } : { status: b.code ?? "unavailable" });
    } catch {
      setOut({ status: "unavailable" });
    } finally {
      setBusy(false);
    }
  }

  function addToCart(s: ConciergeSuggestion) {
    window.dispatchEvent(new CustomEvent<CartHandOff>(CART_EVENT, { detail: { eventId, lines: s.lines, source: "concierge" } }));
    setAdded(true);
    document.querySelector('[data-testid="ticket-grid"]')?.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  const s = out?.suggestion;
  return (
    <div className="mx-auto mt-4 max-w-5xl px-4">
      <details className={`${card} p-4 [&_summary]:cursor-pointer`} data-testid="concierge" data-hydrated={hydrated ? "yes" : "no"}>
        <summary className="font-semibold">{labels.conciergeTitle}</summary>
        <div className="mt-3 space-y-3">
          <p className="text-sm">{labels.conciergeLead}</p>
          <form onSubmit={ask} className="space-y-2">
            <label className="flex flex-col gap-1 text-sm">
              <span>{labels.conciergeLabel}</span>
              <textarea name="message" required maxLength={500} rows={2} className={`${card} w-full min-w-0 bg-transparent p-2`} data-testid="concierge-message" />
            </label>
            <p className="text-xs text-[var(--eps-muted)]">{labels.conciergePrivacy}</p>
            <button
              type="submit"
              disabled={!hydrated || busy}
              className="rounded-[var(--eps-radius)] bg-[var(--eps-primary)] px-4 py-2 font-semibold text-[var(--eps-on-primary)] disabled:opacity-60"
              data-testid="concierge-ask"
            >
              {busy ? labels.conciergeAsking : labels.conciergeAsk}
            </button>
          </form>
          {out && (
            <div role="status" aria-live="polite" className="space-y-2" data-testid="concierge-result" data-status={out.status}>
              {s ? (
                <>
                  <p className="text-sm font-semibold" data-testid="concierge-label">
                    {labels.aiSuggestion}
                    {out.demo ? ` · ${labels.conciergeDemo}` : ""}
                  </p>
                  {s.note && <p className="text-sm break-words">{s.note}</p>}
                  <ul className="space-y-1 text-sm" data-testid="concierge-items">
                    {s.items.map((it) => (
                      <li key={`${it.productId}|${it.day ?? ""}`} className="break-words" data-product={it.productId} data-qty={it.qty}>
                        {it.qty} × {tx(it.name)}
                        {it.day ? ` (${it.day})` : ""}: {money(it.lineMinor, s.currency)}
                      </li>
                    ))}
                  </ul>
                  {s.items.length > 0 && (
                    <p className="font-semibold" data-testid="concierge-total" data-total={s.totalMinor}>
                      {fill(labels.conciergeTotal, { total: money(s.totalMinor, s.currency) })} ·{" "}
                      {tickets(
                        s.items.reduce((n, i) => n + i.qty, 0),
                        locale,
                      )}
                      {s.perPersonMinor !== null ? ` · ${fill(labels.conciergePerPerson, { amount: money(s.perPersonMinor, s.currency) })}` : ""}
                    </p>
                  )}
                  {s.overBudget && <p className="text-sm">{labels.conciergeOverBudget}</p>}
                  {s.dropped.map((d, i) => (
                    <p key={i} className="text-sm" data-testid="concierge-dropped" data-reason={d.reason}>
                      {fill(labels[`drop_${d.reason}`], { name: tx(d.name) })}
                    </p>
                  ))}
                  {s.lines.length > 0 && (
                    <button
                      type="button"
                      onClick={() => addToCart(s)}
                      className="rounded-[var(--eps-radius)] border border-[var(--eps-primary)] px-4 py-2 font-semibold"
                      data-testid="concierge-add"
                    >
                      {labels.conciergeAdd}
                    </button>
                  )}
                  {added && (
                    <p className="text-sm" data-testid="concierge-added">
                      {labels.conciergeAdded}
                    </p>
                  )}
                </>
              ) : (
                <p className="text-sm">
                  {out.status === "rate_limited" || out.status === "budget"
                    ? labels.conciergeRate
                    : out.status === "message_too_long"
                      ? labels.conciergeTooLong
                      : out.status === "no_suggestion" || out.status === "refused"
                        ? labels.conciergeNone
                        : labels.conciergeUnavailable}
                </p>
              )}
            </div>
          )}
        </div>
      </details>
    </div>
  );
}
