// Studio's Audience screen (step 10, G3 Thin): the organiser's own buyers (account and guest) with
// their orders, spend and the marketing consent recorded at checkout (with its time and wording);
// people who erased their data never appear. The CSV export holds consenting buyers; every buyer
// (for service messages) is the owner's only, and each part is audited.
import Link from "next/link";
import { getLocale, getTranslations } from "next-intl/server";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { AudiencePage } from "@/lib/growth/types";
import { formatMoney } from "@/lib/pricing/money";
import { requireStudio } from "@/lib/studio/context";
import { AudienceExport } from "@/components/studio/audience-export";
import { Card } from "@/components/ui/field";

export const metadata = { title: "Audience" };
export const dynamic = "force-dynamic";

type Search = Promise<Record<string, string | undefined>>;
type Export = { actor: string; role: string; scope: string; kind: string; first: boolean; rows: number; at: string };

export default async function AudiencePage({ searchParams }: { searchParams: Search }) {
  const sp = await searchParams;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const role = s.active.role;
  const allowed = role === "owner" || role === "admin";
  // Every buyer is the owner's view only (step 10 review).
  const scope = sp.scope === "all" && role === "owner" ? "all" : "consenting";
  const after = (sp.after ?? "").slice(0, 200);
  const q = new URLSearchParams({ scope, ...(after ? { after } : {}) });
  const [r, ex] = allowed
    ? await Promise.all([organiserCore<AudiencePage>("GET", `/v1/organiser/audience?${q}`), organiserCore<{ exports: Export[] }>("GET", "/v1/organiser/audience/exports")])
    : [null, null];
  const buyers = r?.ok ? r.data.buyers : [];
  const fmtDate = (v: string) => new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { dateStyle: "medium", timeStyle: "short", timeZone: "Europe/Bucharest" }).format(new Date(v));
  return (
    <section className="max-w-5xl space-y-6">
      <h1 className="text-2xl font-bold">{t("audienceTitle")}</h1>
      <p className="text-sm text-muted-foreground">{t("audienceLead")}</p>
      {!allowed && <p role="alert">{t("roleRefused")}</p>}
      {r && !r.ok && <p role="alert">{t("error", { code: r.code })}</p>}
      {allowed && (
        <>
          <nav className="flex flex-wrap gap-4 text-sm" aria-label={t("audienceScope")}>
            <Link href="/studio/audience" aria-current={scope === "consenting" ? "page" : undefined} className={scope === "consenting" ? "font-semibold underline" : "hover:underline"} data-testid="scope-consenting">
              {t("scopeConsenting")}
            </Link>
            {role === "owner" && (
              <Link href="/studio/audience?scope=all" aria-current={scope === "all" ? "page" : undefined} className={scope === "all" ? "font-semibold underline" : "hover:underline"} data-testid="scope-all">
                {t("scopeAll")}
              </Link>
            )}
          </nav>
          <div className="overflow-x-auto rounded-md border">
            <table className="w-full min-w-[40rem] text-sm" data-testid="audience-table">
              <thead className="bg-muted/50 text-left">
                <tr>
                  <th className="px-2 py-1 font-medium">{t("buyer")}</th>
                  <th className="px-2 py-1 font-medium">{t("orders")}</th>
                  <th className="px-2 py-1 font-medium">{t("spent")}</th>
                  <th className="px-2 py-1 font-medium">{t("marketing")}</th>
                </tr>
              </thead>
              <tbody>
                {buyers.map((b) => (
                  <tr key={b.email} className="border-t" data-testid="audience-row" data-email={b.email} data-marketing={b.marketing ? "yes" : "no"}>
                    <td className="px-2 py-1 break-all">
                      <span className="font-medium">{b.name || "—"}</span>
                      <br />
                      <span className="text-muted-foreground">{b.email}</span> {b.account ? "" : <span className="text-xs">({t("guest")})</span>}
                    </td>
                    <td className="px-2 py-1 tabular-nums">{b.orders}</td>
                    <td className="px-2 py-1 tabular-nums whitespace-nowrap">
                      {[b.spentRonMinor ? formatMoney(b.spentRonMinor, "RON", locale) : null, b.spentEurMinor ? formatMoney(b.spentEurMinor, "EUR", locale) : null].filter(Boolean).join(" · ") || "—"}
                    </td>
                    <td className="px-2 py-1">
                      {b.marketing ? t("consentYes", { at: b.consentAt ? fmtDate(b.consentAt) : "" }) : t("consentNo")}
                      {b.consentText && <span className="block text-xs text-muted-foreground">“{b.consentText[locale === "ro" ? "ro" : "en"]}”</span>}
                    </td>
                  </tr>
                ))}
                {buyers.length === 0 && (
                  <tr>
                    <td colSpan={4} className="px-2 py-2 text-muted-foreground">
                      {t("noBuyers")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          {r?.ok && r.data.next && (
            <Link href={`/studio/audience?${new URLSearchParams({ scope, after: r.data.next })}`} className="text-sm text-primary hover:underline" data-testid="audience-next">
              {t("nextPage")}
            </Link>
          )}
          <Card>
            <h2 className="font-semibold">{t("exportTitle")}</h2>
            <p className="text-sm text-muted-foreground">{t("exportLead")}</p>
            <AudienceExport scope="consenting" testId="export-consenting" />
            {role === "owner" && (
              <>
                <p className="text-sm text-muted-foreground">{t("exportAllLead")}</p>
                <AudienceExport scope="all" testId="export-all" />
              </>
            )}
          </Card>
          {ex?.ok && ex.data.exports.length > 0 && (
            <Card>
              <h2 className="font-semibold">{t("exportLog")}</h2>
              <ul className="space-y-1 text-sm" data-testid="export-log">
                {ex.data.exports.map((e, i) => (
                  <li key={i}>
                    {fmtDate(e.at)} · {t(e.scope === "all" ? "scopeAll" : "scopeConsenting")} · {t("exportLogRow", { first: e.first ? "yes" : "no", rows: e.rows, role: e.role })}
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </>
      )}
    </section>
  );
}
