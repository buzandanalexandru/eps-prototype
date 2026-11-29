// Studio's Webhooks screen (step 10, G5 Thin): the organiser's HTTPS endpoints with their event
// types, each delivery's attempts (status, time), Redeliver and Send test event, the secret
// rotation and, for sample organisers, the built-in demo receiver that verifies signatures.
import { getLocale, getTranslations } from "next-intl/server";
import { organiserCore } from "@/lib/checkout/studio-core";
import { coreBaseUrl } from "@/lib/core/url";
import type { WebhookEndpoint } from "@/lib/growth/types";
import { requireStudio } from "@/lib/studio/context";
import { Card, Hint } from "@/components/ui/field";
import { Button } from "@/components/ui/button";
import { RefreshFor, WebhookCreate, WebhookRotate } from "@/components/studio/webhook-forms";
import { deleteWebhookAction, redeliverAction, setWebhookStateAction, testWebhookAction } from "./actions";

export const metadata = { title: "Webhooks" };
export const dynamic = "force-dynamic";

type Search = Promise<Record<string, string | undefined>>;

export default async function WebhooksPage({ searchParams }: { searchParams: Search }) {
  const sp = await searchParams;
  const s = await requireStudio();
  const t = await getTranslations("growth");
  const locale = await getLocale();
  const allowed = s.active.role === "owner" || s.active.role === "admin";
  const r = allowed ? await organiserCore<{ endpoints: WebhookEndpoint[]; eventTypes: string[] }>("GET", "/v1/organiser/webhooks") : null;
  const endpoints = r?.ok ? r.data.endpoints : [];
  const types = r?.ok ? r.data.eventTypes : ["order.paid"];
  const base = coreBaseUrl();
  const sinkUrl = s.active.is_sample && base ? `${base}/v1/public/webhook-sink/${s.active.id}` : null;
  const when = (v: string) => new Intl.DateTimeFormat(locale === "ro" ? "ro-RO" : "en-GB", { dateStyle: "short", timeStyle: "medium", timeZone: "Europe/Bucharest" }).format(new Date(v));
  return (
    <section className="max-w-4xl space-y-6">
      <h1 className="text-2xl font-bold">{t("webhooksTitle")}</h1>
      <p className="text-sm text-muted-foreground">{t("webhooksLead")}</p>
      {(sp.saved === "test" || sp.saved === "redeliver") && <RefreshFor seconds={20} />}
      {sp.saved && (
        <p role="status" className="text-sm font-semibold" data-testid="webhooks-saved">
          {t(`webhookSaved_${["test", "on", "off", "deleted", "redeliver"].includes(sp.saved) ? sp.saved : "test"}`)}
        </p>
      )}
      {sp.error && (
        <p role="alert" className="text-sm font-semibold text-destructive">
          {t("error", { code: sp.error })}
        </p>
      )}
      {!allowed && <p role="alert">{t("roleRefused")}</p>}
      {r && !r.ok && <p role="alert">{t("error", { code: r.code })}</p>}
      <ul className="space-y-3" data-testid="webhook-list">
        {endpoints.map((e) => (
          <li key={e.id}>
            <Card>
              <div className="space-y-2" data-testid="webhook" data-state={e.state}>
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="font-semibold break-all" data-testid="webhook-url-shown">
                      {e.url}
                    </p>
                    <p className="text-sm">
                      {e.eventTypes.join(", ")} · <span data-testid="webhook-state">{t(e.state === "active" ? "active" : "disabledState")}</span>
                      {e.disabledReason ? ` (${e.disabledReason})` : ""}
                    </p>
                    {e.previousSecretUntil && <p className="text-xs text-muted-foreground">{t("previousSecret", { until: when(e.previousSecretUntil) })}</p>}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    {e.state === "active" && (
                      <form action={testWebhookAction.bind(null, e.id)}>
                        <Button type="submit" size="sm" data-testid="webhook-test">
                          {t("sendTest")}
                        </Button>
                      </form>
                    )}
                    <form action={setWebhookStateAction.bind(null, e.id, e.state !== "active")}>
                      <Button type="submit" size="sm" variant="outline">
                        {e.state === "active" ? t("turnOff") : t("turnOn")}
                      </Button>
                    </form>
                    <form action={deleteWebhookAction.bind(null, e.id)}>
                      <Button type="submit" size="sm" variant="outline">
                        {t("remove")}
                      </Button>
                    </form>
                  </div>
                </div>
                <WebhookRotate id={e.id} />
                {e.sink && e.sink.length > 0 && (
                  <div className="rounded-md border p-2 text-sm" data-testid="sink">
                    <p className="font-semibold">{t("sinkTitle")}</p>
                    <ul>
                      {e.sink.map((x, i) => (
                        <li key={i} data-testid="sink-receipt" data-verified={x.verified ? "yes" : "no"}>
                          {when(x.receivedAt)} · <code>{x.eventType}</code> · {x.verified ? t("verified") : t("notVerified")}
                        </li>
                      ))}
                    </ul>
                  </div>
                )}
                <div className="overflow-x-auto">
                  <table className="w-full min-w-[34rem] text-sm" data-testid="delivery-log">
                    <thead className="text-left">
                      <tr>
                        <th className="px-1 py-1 font-medium">{t("eventType")}</th>
                        <th className="px-1 py-1 font-medium">{t("time")}</th>
                        <th className="px-1 py-1 font-medium">{t("attempts")}</th>
                        <th className="px-1 py-1 font-medium">{t("lastStatus")}</th>
                        <th className="px-1 py-1" />
                      </tr>
                    </thead>
                    <tbody>
                      {e.deliveries.map((d) => (
                        <tr key={d.id} className="border-t align-top" data-testid="delivery" data-type={d.eventType} data-state={d.state}>
                          <td className="px-1 py-1">
                            <code>{d.eventType}</code>
                          </td>
                          <td className="px-1 py-1 whitespace-nowrap">{when(d.createdAt)}</td>
                          <td className="px-1 py-1" title={d.log.map((a) => `${when(a.at)} ${a.status || ""} ${a.error ?? ""}`).join("\n")}>
                            {t("attemptsN", { n: d.attempts })} · {t(`delivery_${d.state}`)}
                          </td>
                          <td className="px-1 py-1">
                            {d.lastStatus ?? "—"}
                            {d.lastError ? <span className="block text-xs text-muted-foreground">{d.lastError}</span> : null}
                          </td>
                          <td className="px-1 py-1">
                            {d.state !== "pending" && (
                              <form action={redeliverAction.bind(null, d.id)}>
                                <Button type="submit" size="sm" variant="outline">
                                  {t("redeliver")}
                                </Button>
                              </form>
                            )}
                          </td>
                        </tr>
                      ))}
                      {e.deliveries.length === 0 && (
                        <tr>
                          <td colSpan={5} className="px-1 py-2 text-muted-foreground">
                            {t("noDeliveries")}
                          </td>
                        </tr>
                      )}
                    </tbody>
                  </table>
                </div>
              </div>
            </Card>
          </li>
        ))}
      </ul>
      {allowed && (
        <Card>
          <h2 className="font-semibold">{t("addWebhook")}</h2>
          <WebhookCreate types={types} sinkUrl={sinkUrl} />
          <Hint>{t("webhookRules")}</Hint>
        </Card>
      )}
      <Card>
        <h2 className="font-semibold">{t("verifyTitle")}</h2>
        <p className="text-sm">{t("verifyLead")}</p>
        <pre className="overflow-x-auto rounded bg-muted p-2 text-xs">{`signature = HMAC_SHA256(secret, EPS-Webhook-Timestamp + "." + body)  // hex
EPS-Signature: v1=<signature>[,v1=<previous secret's>]
reject if |now - timestamp| > 300 s; deduplicate on EPS-Webhook-Id`}</pre>
      </Card>
    </section>
  );
}
