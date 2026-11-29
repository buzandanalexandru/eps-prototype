// Studio's Payouts screen (step 10, A5 Thin): who is the merchant of the organiser's sales (EPS,
// or its own account connected through a simulated flow; owners only change it) and the simulated
// weekly payouts of its net revenue (rehearsals excluded). No real payment is made anywhere.
import Link from "next/link";
import { getLocale, getTranslations } from "next-intl/server";
import { organiserCore } from "@/lib/checkout/studio-core";
import { accountChanges, accountForWeek, getPaymentAccount } from "@/lib/growth/payment-account";
import type { Payout } from "@/lib/growth/types";
import { formatMoney } from "@/lib/pricing/money";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { Card } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { switchToPlatformAction } from "./actions";

export const metadata = { title: "Payouts" };
export const dynamic = "force-dynamic";

type Search = Promise<Record<string, string | undefined>>;

export default async function PayoutsPage({ searchParams }: { searchParams: Search }) {
  const sp = await searchParams;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const owner = s.active.role === "owner";
  const { account, changes } = await studioTx(s, async (c) => ({ account: await getPaymentAccount(c), changes: await accountChanges(c) }));
  const finance = ["owner", "admin", "finance"].includes(s.active.role);
  const r = finance ? await organiserCore<{ payouts: Payout[] }>("GET", "/v1/organiser/payouts") : null;
  const payouts = r?.ok ? r.data.payouts : [];
  const day = (v: string) => new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" }).format(new Date(`${v}T12:00:00Z`));
  const dest = (a: { mode: string; account_ref: string | null }) => (a.mode === "own" ? t("ownAccount", { ref: a.account_ref ?? "" }) : t("platformAccount"));
  return (
    <section className="max-w-3xl space-y-6">
      <h1 className="text-2xl font-bold">{t("payoutsTitle")}</h1>
      <p role="note" className="rounded-md border border-amber-500/60 bg-amber-50 p-2 text-sm dark:bg-amber-900/20" data-testid="no-real-payments">
        {t("noRealPayments")}
      </p>
      {sp.saved && (
        <p role="status" className="text-sm font-semibold" data-testid="account-saved">
          {t(sp.saved === "own" ? "savedOwn" : "savedPlatform")}
        </p>
      )}
      {sp.error && (
        <p role="alert" className="text-sm font-semibold text-destructive">
          {t("ownerOnly")}
        </p>
      )}
      <Card>
        <h2 className="font-semibold">{t("accountTitle")}</h2>
        <p className="text-sm" data-testid="account-state" data-mode={account.mode}>
          {account.mode === "own" ? t("accountOwn", { ref: account.account_ref ?? "" }) : t("accountPlatform")}
        </p>
        {owner ? (
          <div className="flex flex-wrap gap-2">
            {account.mode !== "own" && (
              <Link href="/studio/payouts/connect" className="inline-flex min-h-9 items-center rounded-md border px-3 text-sm font-medium hover:bg-muted" data-testid="connect-own">
                {t("connectOwn")}
              </Link>
            )}
            {account.mode === "own" && (
              <form action={switchToPlatformAction}>
                <Button type="submit" size="sm" variant="outline" data-testid="use-platform">
                  {t("usePlatform")}
                </Button>
              </form>
            )}
          </div>
        ) : (
          <p className="text-sm text-muted-foreground" data-testid="account-read-only">
            {t("accountReadOnly")}
          </p>
        )}
        <p className="text-xs text-muted-foreground">{t("accountSwitchRule")}</p>
      </Card>
      <Card>
        <h2 className="font-semibold">{t("payoutsList")}</h2>
        {!finance && <p className="text-sm">{t("roleRefused")}</p>}
        {r && !r.ok && <p role="alert">{t("error", { code: r.code })}</p>}
        <ul className="space-y-1 text-sm" data-testid="payout-list">
          {payouts.map((p) => (
            <li key={`${p.weekStart}-${p.currency}-${p.adjusts ?? ""}`} className="flex flex-wrap justify-between gap-2 border-t py-1" data-testid="payout-row" data-status={p.status}>
              <span>
                {p.adjusts ? t("payoutAdjusts", { week: day(p.adjusts) }) : `${day(p.weekStart)} – ${day(p.weekEnd)}`} · {dest(accountForWeek(changes, p.weekEnd, account))}
              </span>
              <span className="tabular-nums">
                <strong>{formatMoney(p.netMinor, p.currency, locale)}</strong> · {t(p.status === "scheduled" ? "payoutScheduled" : "payoutPaidSimulated")}
              </span>
            </li>
          ))}
          {finance && payouts.length === 0 && <li className="text-muted-foreground">{t("noPayouts")}</li>}
        </ul>
        <p className="text-xs text-muted-foreground">{t("payoutsRule")}</p>
      </Card>
    </section>
  );
}
