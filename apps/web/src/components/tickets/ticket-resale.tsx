"use client";
// Step 9 on the live ticket: sell at no more than face value (with the payout shown before
// listing), delist, transfer to a friend by link or email, and upgrade. The server enforces every
// rule (the cap, closing times, blocked tickets); this only mirrors them.
import { useState } from "react";
import { useTranslations } from "next-intl";
import { formatMoney, type Currency } from "@/lib/pricing";
import { fmtDate } from "@/lib/trip/format";
import type { TicketItem, TripEvent } from "@/lib/trip/timeline";
import { call } from "./api";

type Transfer = { id: string; token: string; expiresAt: string; recipientHint?: string };
type OrderRef = { orderId: string };

const btn = "rounded-md bg-foreground px-3 py-2 text-sm font-semibold text-background disabled:opacity-50";
const btn2 = "rounded-md border px-3 py-2 text-sm font-semibold disabled:opacity-50";
const input = "w-full rounded-md border bg-background px-2 py-2";

/** Major units typed by the fan (52,50 or 52.50) to minor units; NaN when not a number. */
export function toMinor(v: string): number {
  const s = v.trim().replace(/\s/g, "").replace(",", ".");
  if (!/^\d{1,7}(\.\d{1,2})?$/.test(s)) return NaN;
  const [a, b = ""] = s.split(".");
  return Number(a) * 100 + Number((b + "00").slice(0, 2));
}

export function TicketResale(props: { event: TripEvent; item: TicketItem; locale: string; shopBase: string | null; onChange: (item: TicketItem) => void }) {
  const { event, item, locale, shopBase, onChange } = props;
  const t = useTranslations("resale");
  const tz = event.timezone || "Europe/Bucharest";
  const money = (m: number) => formatMoney(m, event.currency as Currency, locale === "ro" ? "ro" : "en");
  const base = `/api/fan/me/tickets/${item.id}`;
  const r = item.resale;
  const [mode, setMode] = useState<"none" | "sell" | "transfer">("none");
  const [price, setPrice] = useState(() => (r ? (r.maxPriceMinor / 100).toFixed(2) : ""));
  const [email, setEmail] = useState("");
  const [link, setLink] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const fresh = async (method: "POST", path: string, body: unknown) => {
    setBusy(true);
    setError(null);
    const a = await call<TripEvent>(method, `${base}/${path}`, body);
    setBusy(false);
    if (a.status === 200 && a.body.items?.[0]) {
      onChange(a.body.items[0]);
      setMode("none");
      return true;
    }
    setError(a.body.code ?? "EPS-UNAVAILABLE");
    return false;
  };

  if (!r && !item.upgrades?.length) return null;
  const minor = toMinor(price);
  const fee = r?.feeMinor ?? 0;
  const valid = !!r && Number.isFinite(minor) && minor > fee && minor <= r.maxPriceMinor;

  return (
    <div className="space-y-3 print:hidden" data-testid="ticket-resale">
      {r?.listing && (
        <div className="space-y-2 rounded-xl border border-amber-500 p-3" data-testid="listed" data-listing-id={r.listing.id}>
          <p className="font-semibold">{t("listedTitle")}</p>
          <p className="text-sm" data-testid="listed-price">
            {t("listedLead", { price: money(r.listing.priceMinor), payout: money(r.listing.payoutMinor) })}
          </p>
          <p className="text-sm text-muted-foreground">{t("listedCode")}</p>
          {r.listing.held ? (
            <p className="text-sm font-semibold" data-testid="listing-held">
              {t("held")}
            </p>
          ) : (
            <button type="button" className={btn2} disabled={busy} onClick={() => void fresh("POST", "resale/withdraw", {})} data-testid="delist">
              {t("delist")}
            </button>
          )}
        </div>
      )}

      {item.transfer && (
        <div className="space-y-2 rounded-xl border p-3" data-testid="transfer-pending">
          <p className="font-semibold">{t("transferPending")}</p>
          <p className="text-sm">
            {item.transfer.recipientHint ? t("transferFor", { who: item.transfer.recipientHint }) + " " : ""}
            {t("transferUntil", { date: fmtDate(item.transfer.expiresAt, locale, tz) })}
          </p>
          {link && <LinkBox link={link} />}
          <button type="button" className={btn2} disabled={busy} onClick={() => void fresh("POST", "transfer/cancel", {}).then((ok) => ok && setLink(null))} data-testid="transfer-cancel">
            {t("transferCancel")}
          </button>
        </div>
      )}

      {r && !r.listing && !item.transfer && (
        <div className="space-y-2 rounded-xl border p-3" data-testid="resale-actions">
          <p className="font-semibold">{t("title")}</p>
          {r.canList ? (
            <>
              <p className="text-sm">{t("lead", { face: money(item.faceMinor ?? r.maxPriceMinor) })}</p>
              {r.closesAt && <p className="text-xs text-muted-foreground" data-testid="resale-closes">{t("closesAt", { date: fmtDate(r.closesAt, locale, tz, true) })}</p>}
              <div className="flex flex-wrap gap-2">
                <button type="button" className={btn2} onClick={() => setMode(mode === "sell" ? "none" : "sell")} data-testid="sell">
                  {t("sell")}
                </button>
                <button type="button" className={btn2} onClick={() => setMode(mode === "transfer" ? "none" : "transfer")} data-testid="transfer">
                  {t("transfer")}
                </button>
              </div>
            </>
          ) : (
            <p className="text-sm" data-testid="resale-blocked">
              {t.has(`blocked.${r.blocked}`) ? t(`blocked.${r.blocked}`) : t("blocked.other")}
            </p>
          )}
          {mode === "sell" && (
            <form
              className="space-y-2"
              data-testid="sell-form"
              onSubmit={(e) => {
                e.preventDefault();
                if (valid) void fresh("POST", "resale", { priceMinor: minor });
              }}
            >
              <label className="grid gap-1 text-sm">
                {t("price", { currency: event.currency })}
                <input className={input} inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} data-testid="sell-price" aria-describedby="sell-preview" />
              </label>
              <p className="text-xs text-muted-foreground">{t("max", { max: money(r.maxPriceMinor) })}</p>
              <dl id="sell-preview" className="grid grid-cols-[1fr_auto] gap-x-3 text-sm" data-testid="payout-preview">
                <dt>{t("buyerPays")}</dt>
                <dd className="text-right tabular-nums" data-testid="buyer-pays">
                  {Number.isFinite(minor) ? money(minor) : "—"}
                </dd>
                <dt>{t("fee")}</dt>
                <dd className="text-right tabular-nums">{money(fee)}</dd>
                <dt className="font-semibold">{t("youReceive")}</dt>
                <dd className="text-right font-semibold tabular-nums" data-testid="you-receive">
                  {Number.isFinite(minor) && minor > fee ? money(minor - fee) : "—"}
                </dd>
              </dl>
              {!valid && price !== "" && (
                <p role="status" className="text-sm font-semibold" data-testid="price-invalid">
                  {t("priceInvalid", { max: money(r.maxPriceMinor), min: money(fee + 1) })}
                </p>
              )}
              <p className="text-xs text-muted-foreground">{t("payoutNote")}</p>
              <button type="submit" className={btn} disabled={busy || !valid} data-testid="sell-confirm">
                {t("list")}
              </button>
            </form>
          )}
          {mode === "transfer" && (
            <form
              className="space-y-2"
              data-testid="transfer-form"
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                setError(null);
                const a = await call<Transfer>("POST", `${base}/transfer`, email.trim() ? { email: email.trim() } : {});
                setBusy(false);
                if (a.status === 200 && a.body.token) {
                  setLink(`${window.location.origin}/transfer/${a.body.token}`);
                  const re = await call<TripEvent>("GET", `/api/fan/me/tickets/${item.id}`);
                  if (re.status === 200 && re.body.items?.[0]) onChange(re.body.items[0]);
                  setMode("none");
                } else setError(a.body.code ?? "EPS-UNAVAILABLE");
              }}
            >
              <p className="text-sm">{t("transferLead")}</p>
              <label className="grid gap-1 text-sm">
                {t("transferEmail")}
                <input className={input} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="off" data-testid="transfer-email" />
              </label>
              <button type="submit" className={btn} disabled={busy} data-testid="transfer-create">
                {t("transferCreate")}
              </button>
            </form>
          )}
        </div>
      )}

      {item.upgrades && item.upgrades.length > 0 && shopBase && (
        <div className="space-y-2 rounded-xl border p-3" data-testid="upgrades">
          <p className="font-semibold">{t("upgradeTitle")}</p>
          {item.upgrades.map((u) => (
            <button
              key={u.toProductId}
              type="button"
              className={`${btn} block w-full text-left`}
              disabled={busy}
              data-testid="upgrade"
              onClick={async () => {
                setBusy(true);
                setError(null);
                const a = await call<OrderRef>("POST", `${base}/upgrade`, { toProductId: u.toProductId, locale: locale === "en" ? "en" : "ro" });
                if ((a.status === 201 || a.status === 200) && a.body.orderId) {
                  // eslint-disable-next-line @next/next/no-location-assign-relative-destination
                  window.location.assign(`${shopBase}/checkout?order=${a.body.orderId}`);
                  return;
                }
                setBusy(false);
                setError(a.body.code ?? "EPS-UNAVAILABLE");
              }}
            >
              {t("upgradeTo", { product: u.name[locale === "ro" ? "ro" : "en"] || u.name.en, price: money(u.priceMinor) })}
            </button>
          ))}
          <p className="text-xs text-muted-foreground">{t("upgradeNote")}</p>
        </div>
      )}

      {error && (
        <p role="alert" className="text-sm" data-testid="resale-error">
          {t.has(`errors.${error}`) ? t(`errors.${error}`) : t("errors.other", { code: error })}
        </p>
      )}
    </div>
  );
}

function LinkBox({ link }: { link: string }) {
  const t = useTranslations("resale");
  const [copied, setCopied] = useState(false);
  return (
    <div className="space-y-1" data-testid="transfer-link-box">
      <p className="text-sm">{t("transferLinkLead")}</p>
      <input readOnly className="w-full rounded-md border bg-background px-2 py-2 text-xs" value={link} data-testid="transfer-link" onFocus={(e) => e.currentTarget.select()} />
      <button
        type="button"
        className="rounded-md border px-3 py-1 text-sm"
        onClick={() => {
          void navigator.clipboard?.writeText(link).then(() => setCopied(true));
        }}
      >
        {copied ? t("copied") : t("copy")}
      </button>
    </div>
  );
}
