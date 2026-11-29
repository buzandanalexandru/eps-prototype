// A transfer link (step 9, F6, design D4): what the friend is offered (event and product only,
// never the sender or anyone's personal data) and Accept, signed in. The token is a capability: the
// page is private, never cached, never indexed and sends no Referer.
import { getLocale, getTranslations } from "next-intl/server";
import Link from "next/link";
import { RetryRefresh } from "@/components/studio/retry-refresh";
import { AcceptTransfer } from "@/components/tickets/accept-transfer";
import { coreBaseUrl } from "@/lib/core/url";
import { fanCore } from "@/lib/fan/core";
import { fmtDate } from "@/lib/trip/format";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  const t = await getTranslations("transfer");
  return { title: t("title"), robots: { index: false, follow: false } };
}

type View = { state: string; eventName: { ro: string; en: string }; productName: { ro: string; en: string }; startsAt: string; expiresAt: string; forEmail: boolean; ticketId?: string };

async function load(token: string): Promise<{ status: number; view?: View; signedIn: boolean }> {
  if (!/^[A-Za-z0-9_-]{22}$/.test(token)) return { status: 404, signedIn: false };
  // Signed in: the core also says whether this account accepted it (its ticket's link).
  const mine = await fanCore<View>("GET", `/v1/ticket-transfers/${token}`);
  if (mine.ok) return { status: 200, view: mine.data, signedIn: true };
  if (mine.status !== 401) return { status: mine.status, signedIn: true };
  const base = coreBaseUrl();
  if (!base) return { status: 503, signedIn: false };
  try {
    const res = await fetch(`${base}/v1/ticket-transfers/${token}`, { cache: "no-store", signal: AbortSignal.timeout(8000) });
    if (!res.ok) return { status: res.status, signedIn: false };
    return { status: 200, view: (await res.json()) as View, signedIn: false };
  } catch {
    return { status: 503, signedIn: false };
  }
}

export default async function TransferPage({ params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  const t = await getTranslations("transfer");
  const locale = (await getLocale()) === "en" ? "en" : "ro";
  const r = await load(token);
  if (r.status !== 200 || !r.view) {
    return (
      <section className="space-y-2" data-testid="transfer-invalid">
        <h1 className="text-2xl font-bold">{r.status === 503 ? t("unavailable") : t("invalid")}</h1>
        {r.status === 503 ? <RetryRefresh /> : <p>{t("invalidLead")}</p>}
      </section>
    );
  }
  const v = r.view;
  const name = (x: { ro: string; en: string }) => x[locale] || x.en;
  return (
    <section className="space-y-4" data-testid="transfer-page" data-state={v.state}>
      <h1 className="text-2xl font-bold">{t("title")}</h1>
      <div className="space-y-1 rounded-xl border p-4">
        <p className="text-lg font-semibold break-words" data-testid="transfer-event">
          {name(v.eventName)}
        </p>
        <p className="break-words" data-testid="transfer-product">
          {name(v.productName)}
        </p>
        {v.startsAt && <p className="text-sm">{fmtDate(v.startsAt, locale, "Europe/Bucharest")}</p>}
      </div>
      {v.state === "pending" && (
        <>
          <p>{t("lead")}</p>
          {v.forEmail && <p className="text-sm">{t("forEmail")}</p>}
          <p className="text-sm text-muted-foreground">{t("until", { date: fmtDate(v.expiresAt, locale, "Europe/Bucharest") })}</p>
          {r.signedIn ? (
            <AcceptTransfer token={token} />
          ) : (
            <Link href={`/sign-in?next=/transfer/${token}`} className="inline-block rounded-md bg-foreground px-3 py-2 font-semibold text-background" data-testid="transfer-sign-in">
              {t("signInToAccept")}
            </Link>
          )}
        </>
      )}
      {v.state === "accepted" && (
        <div className="space-y-2" data-testid="transfer-accepted">
          <p className="font-semibold">{t("accepted")}</p>
          {v.ticketId && (
            <Link href={`/wallet/tickets/${v.ticketId}`} className="font-semibold underline" data-testid="transfer-open-ticket">
              {t("openTicket")}
            </Link>
          )}
        </div>
      )}
      {(v.state === "cancelled" || v.state === "expired") && (
        <p className="font-semibold" data-testid="transfer-ended">
          {t("ended")}
        </p>
      )}
    </section>
  );
}
