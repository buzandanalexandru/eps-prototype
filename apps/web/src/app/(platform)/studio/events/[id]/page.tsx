import { notFound } from "next/navigation";
import { getLocale, getTranslations } from "next-intl/server";
import { lt } from "@/lib/studio/text";
import { listVenues, loadEventGraph } from "@/lib/catalogue/domain";
import { groupLineup } from "@/lib/catalogue/lineup";
import { eventReadiness } from "@/lib/catalogue/readiness";
import { closesNextDay } from "@/lib/catalogue/time";
import { nextYearOffset } from "@/lib/catalogue/editions";
import { listBrands } from "@/lib/organisers/domain";
import { FEE_POLICIES } from "@/lib/pricing";
import { requireStudio, studioTx } from "@/lib/studio/context";
import { ActionForm, FieldError } from "@/components/studio/action-form";
import { EventFields } from "@/components/studio/event-fields";
import { EventNav } from "@/components/studio/event-nav";
import { ReadinessList } from "@/components/studio/readiness-list";
import { PublicationStateCard } from "@/components/studio/publication-state";
import { publicationState } from "@/lib/snapshot/publish";
import { Card, Check, Hint, Input, Label, Select } from "@/components/ui/field";
import {
  addLineupAction,
  copyEditionAction,
  deleteEventAction,
  deleteLineupAction,
  saveEventAction,
  setDaysAction,
  setEventFeePolicyAction,
  setRulesAction,
  setSquadAction,
  setResaleAction,
  addUpgradeAction,
  removeUpgradeAction,
} from "../../actions";
import { toLocalInput } from "@/lib/catalogue/time";
import { organiserCore } from "@/lib/checkout/studio-core";
import type { components } from "@/lib/core/schema";
import { formatMoney, type Currency } from "@/lib/pricing/money";
import { aiDraftOf } from "@/lib/ai/copilot/save";

export const metadata = { title: "Event" };

export default async function EventPage({ params, searchParams }: { params: Promise<{ id: string }>; searchParams: Promise<{ copied?: string }> }) {
  const { id } = await params;
  const { copied } = await searchParams;
  const s = await requireStudio();
  const t = await getTranslations("events");
  const tf = await getTranslations("fees");
  const locale = await getLocale();
  const data = await studioTx(s, async (c) => {
    const g = await loadEventGraph(c, id);
    if (!g) return null;
    return { g, brands: await listBrands(c), venues: await listVenues(c), publication: await publicationState(c, id), ai: await aiDraftOf(c, id) };
  });
  if (!data) notFound();
  const { g, brands, venues, publication, ai } = data;
  const ev = g.event;
  const problems = eventReadiness(g);
  const grouped = groupLineup(g.days, g.lineup);
  const owner = s.active.role === "owner";
  const defaultOffset = nextYearOffset(ev.starts_at, ev.timezone);
  const many = g.days.length > 14;
  // Review 15: the event's resale, transfer, waitlist and upgrade figures (when resale or upgrades are on).
  const stats =
    ev.resale_enabled || (Array.isArray(ev.upgrade_paths) && ev.upgrade_paths.length > 0)
      ? await organiserCore<components["schemas"]["ResaleStats"]>("GET", `/v1/organiser/events/${id}/resale-stats`)
      : null;
  return (
    <section className="space-y-6">
      <EventNav g={g} current="details" />
      {ai && ev.status === "draft" && (
        <p role="status" className="rounded-md border border-amber-500/60 bg-amber-50 p-3 text-sm font-semibold dark:bg-amber-900/20" data-testid="ai-draft-banner">
          {t("aiDraft")} {ai.demo ? t("aiDraftDemo") : ""}
        </p>
      )}
      {copied && (
        <p role="status" className="rounded-md border border-emerald-500/50 p-3 text-sm" data-testid="copied">
          {t("copiedLead")}
        </p>
      )}
      <PublicationStateCard state={publication} />
      <ReadinessList problems={problems} />

      <Card>
        <h2 className="font-semibold">{t("details")}</h2>
        <ActionForm action={saveEventAction.bind(null, ev.id)} submit={t("save")} testId="event-form">
          <EventFields ev={ev} brands={brands} venues={venues} />
        </ActionForm>
      </Card>

      <Card id="days">
        <h2 className="font-semibold">{t("days")}</h2>
        <Hint>{t("daysHint")}</Hint>
        <ActionForm action={setDaysAction.bind(null, ev.id)} submit={t("saveDays")} testId="days-form">
          <details open={!many}>
            <summary className="cursor-pointer text-sm">{t("dayCount", { n: g.days.length })}</summary>
            <ul className="space-y-2 pt-2" data-testid="days">
              {g.days.map((d, i) => (
                <li key={d.id} className="flex flex-wrap items-end gap-2" data-testid="day">
                  <input type="hidden" name={`days.${i}.day`} value={d.day} />
                  <span className="w-28 text-sm font-medium">{d.day}</span>
                  <Label className="w-28">
                    {t("opens")}
                    <Input type="time" name={`days.${i}.opens`} defaultValue={d.opens} />
                  </Label>
                  <Label className="w-28">
                    {t("closes")}
                    <Input type="time" name={`days.${i}.closes`} defaultValue={d.closes} />
                  </Label>
                  {closesNextDay(d.opens, d.closes) && <span className="text-xs text-muted-foreground">{t("nextMorning")}</span>}
                  <Check name={`days.${i}.remove`} label={t("removeDay")} />
                </li>
              ))}
            </ul>
          </details>
          <div className="flex flex-wrap items-end gap-2">
            <Label className="w-40">
              {t("addDay")}
              <Input type="date" name="add.day" />
            </Label>
            <Label className="w-28">
              {t("opens")}
              <Input type="time" name="add.opens" defaultValue="18:00" />
            </Label>
            <Label className="w-28">
              {t("closes")}
              <Input type="time" name="add.closes" defaultValue="23:00" />
            </Label>
          </div>
          <FieldError name="days" />
        </ActionForm>
      </Card>

      <Card id="lineup">
        <h2 className="font-semibold">{t("lineup")}</h2>
        {g.lineup.length === 0 && <p className="text-sm text-muted-foreground">{t("noLineup")}</p>}
        <div className="space-y-3" data-testid="lineup">
          {grouped
            .filter((d) => d.stages.length)
            .map((d) => (
              <div key={d.day.id}>
                <h3 className="text-sm font-semibold">{d.day.day}</h3>
                {d.stages.map((st) => (
                  <div key={st.stage} className="pl-2">
                    <p className="text-xs font-medium text-muted-foreground">{st.stage || t("noStage")}</p>
                    <ul className="text-sm">
                      {st.slots.map((x) => (
                        <li key={x.id} className="flex flex-wrap items-center gap-2">
                          <span className="tabular-nums">{x.starts}</span> <span className="min-w-0 break-words">{x.artist}</span>
                          <ActionForm action={deleteLineupAction.bind(null, ev.id, x.id)} submit={t("remove")} variant="outline" className="inline-flex space-y-0" />
                        </li>
                      ))}
                    </ul>
                  </div>
                ))}
              </div>
            ))}
        </div>
        {g.days.length > 0 && (
          <ActionForm action={addLineupAction.bind(null, ev.id)} submit={t("addArtist")} testId="lineup-form">
            <div className="grid gap-2 sm:grid-cols-4">
              <Label>
                {t("day")}
                <Select name="dayId">
                  {g.days.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.day}
                    </option>
                  ))}
                </Select>
              </Label>
              <Label>
                {t("artist")}
                <Input name="artist" />
                <FieldError name="artist" />
              </Label>
              <Label>
                {t("stage")}
                <Input name="stage" list="stages" />
                <datalist id="stages">
                  {(venues.find((v) => v.id === ev.venue_id)?.stages ?? []).map((x) => (
                    <option key={x} value={x} />
                  ))}
                </datalist>
              </Label>
              <Label>
                {t("startTime")}
                <Input name="starts" type="time" />
                <FieldError name="starts" />
              </Label>
            </div>
          </ActionForm>
        )}
      </Card>

      <Card id="rules">
        <h2 className="font-semibold">{t("rules")}</h2>
        <Hint>{t("rulesHint")}</Hint>
        <p className="text-sm" data-testid="rules-summary">
          {ev.min_age ? t("minAgeSummary", { n: ev.min_age }) : t("noMinAge")}
          {ev.consent_under_age ? ` · ${t("consentSummary", { n: ev.consent_under_age })}` : ""}
          {ev.max_per_account ? ` · ${t("maxAccountSummary", { n: ev.max_per_account })}` : ""}
        </p>
        <ActionForm action={setRulesAction.bind(null, ev.id)} submit={t("saveRules")} testId="rules-form">
          <div className="grid gap-3 sm:grid-cols-3">
            <Label>
              {t("minAge")}
              <Input name="minAge" inputMode="numeric" defaultValue={ev.min_age ?? ""} />
              <FieldError name="minAge" />
            </Label>
            <Label>
              {t("consentUnderAge")}
              <Input name="consentUnderAge" inputMode="numeric" defaultValue={ev.consent_under_age ?? ""} />
              <FieldError name="consentUnderAge" />
            </Label>
            <Label>
              {t("maxPerAccount")}
              <Input name="maxPerAccount" inputMode="numeric" defaultValue={ev.max_per_account ?? ""} />
              <FieldError name="maxPerAccount" />
            </Label>
          </div>
          <Hint>{t("maxPerOrderHint")}</Hint>
        </ActionForm>
      </Card>

      <Card id="squad">
        <h2 className="font-semibold">{t("squadTitle")}</h2>
        <Hint>{t("squadHint")}</Hint>
        <p className="text-sm" data-testid="squad-summary">
          {ev.squad_enabled ? t("squadOn", { n: ev.squad_window_minutes }) : t("squadOff")}
        </p>
        <ActionForm action={setSquadAction.bind(null, ev.id)} submit={t("saveSquad")} testId="squad-form">
          <div className="grid gap-3 sm:grid-cols-2">
            <Check name="squadEnabled" label={t("squadEnabled")} defaultChecked={ev.squad_enabled} data-testid="squad-enabled" />
            <Label>
              {t("squadWindow")}
              <Input name="squadWindow" inputMode="numeric" defaultValue={ev.squad_window_minutes} data-testid="squad-window" />
              <FieldError name="windowMinutes" />
            </Label>
          </div>
          <Hint>{t("squadPublishHint")}</Hint>
        </ActionForm>
      </Card>

      <Card id="resale">
        <h2 className="font-semibold">{t("resaleTitle")}</h2>
        <Hint>{t("resaleHint")}</Hint>
        <p className="text-sm" data-testid="resale-summary">
          {ev.resale_enabled ? t("resaleOn", { minutes: ev.resale_close_minutes, fee: (Number(ev.resale_fee_minor) / 100).toFixed(2) }) : t("resaleOff")}
        </p>
        <ActionForm action={setResaleAction.bind(null, ev.id, ev.timezone)} submit={t("saveResale")} testId="resale-form">
          <div className="grid gap-3 sm:grid-cols-2">
            <Check name="resaleEnabled" label={t("resaleEnabled")} defaultChecked={ev.resale_enabled} data-testid="resale-enabled" />
            <Label>
              {t("resaleOpensAt")}
              <Input type="datetime-local" name="resaleOpensAt" defaultValue={ev.resale_opens_at ? toLocalInput(new Date(ev.resale_opens_at), ev.timezone) : ""} />
              <FieldError name="opensAt" />
            </Label>
            <Label>
              {t("resaleCloseMinutes")}
              <Input name="resaleCloseMinutes" inputMode="numeric" defaultValue={ev.resale_close_minutes} data-testid="resale-close" />
              <FieldError name="closeMinutes" />
            </Label>
            <Label>
              {t("resaleFee")}
              <Input name="resaleFee" inputMode="decimal" defaultValue={(Number(ev.resale_fee_minor) / 100).toFixed(2)} data-testid="resale-fee" />
              <FieldError name="feeMinor" />
            </Label>
          </div>
          <Hint>{t("resalePublishHint")}</Hint>
        </ActionForm>
      </Card>

      {stats && (
        <Card id="resale-stats">
          <h2 className="font-semibold">{t("statsTitle")}</h2>
          {stats.ok ? (
            <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-sm sm:grid-cols-3" data-testid="resale-stats">
              {(
                [
                  ["statsListed", String(stats.data.listed)],
                  ["statsSold", String(stats.data.sold)],
                  ["statsPayouts", formatMoney(stats.data.payoutsMinor, stats.data.currency as Currency, locale === "en" ? "en" : "ro")],
                  ["statsFees", formatMoney(stats.data.feesMinor, stats.data.currency as Currency, locale === "en" ? "en" : "ro")],
                  ["statsTransfers", `${stats.data.transfers} (+${stats.data.pendingTransfers})`],
                  ["statsWaiting", String(stats.data.waiting)],
                  ["statsAllocated", String(stats.data.allocated)],
                  ["statsFailedCaptures", String(stats.data.failedCaptures)],
                  ["statsUpgrades", String(stats.data.upgrades)],
                  ["statsUpgradeRevenue", formatMoney(stats.data.upgradeRevenueMinor, stats.data.currency as Currency, locale === "en" ? "en" : "ro")],
                ] as const
              ).map(([k, v]) => (
                <div key={k} className="min-w-0">
                  <dt className="text-muted-foreground">{t(k)}</dt>
                  <dd className="font-semibold" data-testid={k}>
                    {v}
                  </dd>
                </div>
              ))}
            </dl>
          ) : (
            <Hint>{t("statsUnavailable")}</Hint>
          )}
        </Card>
      )}

      <Card id="upgrades">
        <h2 className="font-semibold">{t("upgradesTitle")}</h2>
        <Hint>{t("upgradesHint")}</Hint>
        <ul className="space-y-2" data-testid="upgrade-paths">
          {(ev.upgrade_paths ?? []).map((u) => {
            const name = (id: string) => {
              const p = g.products.find((x) => x.id === id);
              return p ? lt(p.name, locale) || p.id : id;
            };
            return (
              <li key={`${u.fromProductId}>${u.toProductId}`} className="flex flex-wrap items-center justify-between gap-2 text-sm" data-testid="upgrade-path">
                <span>{t("upgradePath", { from: name(u.fromProductId), to: name(u.toProductId), fee: (u.feeMinor / 100).toFixed(2) })}</span>
                <ActionForm action={removeUpgradeAction.bind(null, ev.id, u.fromProductId, u.toProductId)} submit={t("removeUpgrade")} variant="outline" />
              </li>
            );
          })}
          {(ev.upgrade_paths ?? []).length === 0 && <li className="text-sm text-muted-foreground">{t("noUpgrades")}</li>}
        </ul>
        <ActionForm action={addUpgradeAction.bind(null, ev.id)} submit={t("addUpgrade")} testId="upgrade-form">
          <div className="grid gap-3 sm:grid-cols-3">
            <Label>
              {t("upgradeFrom")}
              <Select name="upgradeFrom" data-testid="upgrade-from">
                {g.products.filter((p) => p.type !== "add_on").map((p) => (
                  <option key={p.id} value={p.id}>
                    {lt(p.name, locale) || p.id}
                  </option>
                ))}
              </Select>
            </Label>
            <Label>
              {t("upgradeTo")}
              <Select name="upgradeTo" data-testid="upgrade-to">
                {g.products.filter((p) => p.type !== "add_on").map((p) => (
                  <option key={p.id} value={p.id}>
                    {lt(p.name, locale) || p.id}
                  </option>
                ))}
              </Select>
            </Label>
            <Label>
              {t("upgradeFee")}
              <Input name="upgradeFee" inputMode="decimal" defaultValue="0" data-testid="upgrade-fee" />
            </Label>
          </div>
          <FieldError name="form" />
        </ActionForm>
      </Card>

      <Card id="fee-policy">
        <h2 className="font-semibold">{tf("eventOverride")}</h2>
        <p className="text-sm" data-testid="event-policy">
          {ev.fee_policy ? tf("overrideInForce", { policy: tf(`policies.${ev.fee_policy}.name`) }) : tf("usesOrganiser", { policy: tf(`policies.${g.organiserPolicy}.name`) })}
        </p>
        {owner ? (
          <ActionForm action={setEventFeePolicyAction.bind(null, ev.id)} submit={tf("save")} testId="event-policy-form">
            <Select name="policy" defaultValue={ev.fee_policy ?? ""} aria-label={tf("eventOverride")}>
              <option value="">{tf("noOverride")}</option>
              {FEE_POLICIES.map((p) => (
                <option key={p} value={p}>
                  {tf(`policies.${p}.name`)}
                </option>
              ))}
            </Select>
          </ActionForm>
        ) : (
          <p className="text-sm text-muted-foreground">{tf("ownerOnly")}</p>
        )}
      </Card>

      <Card id="edition">
        <h2 className="font-semibold">{t("copyTitle")}</h2>
        <Hint>{t("copyLead")}</Hint>
        <ActionForm action={copyEditionAction.bind(null, ev.id)} submit={t("copy")} testId="copy-form">
          <Label className="w-48">
            {t("offsetDays")}
            <Input name="offsetDays" inputMode="numeric" defaultValue={defaultOffset} />
            <FieldError name="offsetDays" />
          </Label>
        </ActionForm>
      </Card>

      {ev.status === "draft" && (
        <Card>
          <h2 className="font-semibold">{t("deleteTitle")}</h2>
          <ActionForm action={deleteEventAction.bind(null, ev.id)} submit={t("delete")} variant="destructive" />
        </Card>
      )}
    </section>
  );
}
