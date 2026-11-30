// The copilot's three proposals (step 11, design D3) and their pure validation. The model fills
// small, strict tool inputs; our code turns each into the catalogue's and the builder's own inputs
// and validates them with the same zod schemas a hand-built draft goes through (eventSchema,
// venueSchema, poolSchema, productSchema, ladderSchema, the storefront tokens schema), plus
// cross-checks: the event is in the future, products use existing pools of the right scope and the
// event's days, ladders rise, capacities and prices stay in a sane range, every brand language has
// its text and the theme passes the brand kit's contrast check. Nothing here touches the database.
import * as z from "zod";
import { eventSchema, ladderSchema, poolSchema, productSchema, venueSchema, type ProductInput } from "../../catalogue/schema";
import { DATE_PATTERN, TIME_PATTERN, dateRange, dayWindow, isTimeZone, localDate, zonedToUtc } from "../../catalogue/time";
import { contrastFailures } from "../../storefront/contrast";
import { FONT_IDS } from "../../storefront/fonts";
import { MODES, RADII, paletteSchema, strictSchemaOf, tokensSchema, type Locale, type Tokens } from "../../storefront/schema";
import { TEMPLATE_IDS, type TemplateId } from "../../storefront/templates";
import { plainToolSchema } from "../model-client";

/** Sanity caps for AI drafts (a hand-built draft may go further; the organiser edits it there). */
export const AI_CAPS = { poolCapacity: 250_000, priceMinor: 10_000_000, days: 31, maxPerOrder: 20, maxPerAccount: 50 } as const;

const l10n = (max: number) => z.strictObject({ ro: z.string().max(max), en: z.string().max(max) });
const date = z.string().regex(DATE_PATTERN);
const time = z.string().regex(TIME_PATTERN);
const key = z.string().regex(/^[a-z0-9_-]{1,30}$/);

export const eventProposal = z.strictObject({
  name: l10n(120).describe("Event name in Romanian and English"),
  description: l10n(1500).describe("Two or three sentences for fans, plain text, in Romanian and English"),
  timezone: z.string().max(60).describe("IANA time zone, e.g. Europe/Bucharest"),
  first_day: date.describe("First event day, YYYY-MM-DD, in the future"),
  last_day: date.describe("Last event day, YYYY-MM-DD"),
  opens: time.describe("Gates open each day, HH:MM"),
  closes: time.describe("Gates close each day, HH:MM (may be after midnight)"),
  venue: z.strictObject({ name: z.string().max(120), address: z.string().max(300) }),
  lineup: z.array(z.strictObject({ artist: z.string().max(120), day: date, stage: z.string().max(60), starts: time })).max(40).describe("Only artists the brief names; empty when it names none"),
  min_age: z.int().nullable(),
  max_per_account: z.int().nullable().describe("Most tickets one fan may buy, or null"),
});
export type EventProposal = z.infer<typeof eventProposal>;

export const productsProposal = z.strictObject({
  pools: z
    .array(z.strictObject({ key, name: z.string().max(120), capacity: z.int(), scope: z.enum(["event", "day"]).describe("event: one capacity for the whole event; day: the capacity applies to each day") }))
    .max(10),
  products: z
    .array(
      z.strictObject({
        key,
        type: z.enum(["pass", "day_ticket", "add_on"]).describe("pass: every day; day_ticket: one day; add_on: extra such as parking or camping"),
        name: l10n(120),
        perks: z.array(l10n(120)).max(6),
        zone: z.string().max(60).nullable().describe("Pass zone (General, VIP...), null for other types"),
        day: date.nullable().describe("day_ticket: the day it admits, or null to let the fan pick a day; null for other types"),
        pool_keys: z.array(key).max(3),
        max_per_order: z.int(),
        ladder: z.strictObject({
          mode: z.enum(["by_date", "by_sales"]),
          steps: z
            .array(z.strictObject({ from_day: date.nullable().describe("by_date: the day this price starts; null on the first step"), after_sold: z.int().nullable().describe("by_sales: units sold before this price; null on the first step"), price_minor: z.int().describe("Ticket price in minor units of the shop currency (299 RON = 29900), before platform fees") }))
            .max(8),
        }),
      }),
    )
    .max(12),
});
export type ProductsProposal = z.infer<typeof productsProposal>;

export const storefrontProposal = z.strictObject({
  template_id: z.enum(TEMPLATE_IDS),
  mode: z.enum(MODES),
  light: paletteSchema,
  dark: paletteSchema,
  font_heading: z.enum(FONT_IDS),
  font_body: z.enum(FONT_IDS),
  radius: z.enum(RADII),
  tagline: l10n(200).describe("One line under the shop name, in Romanian and English"),
});
export type StorefrontProposal = z.infer<typeof storefrontProposal>;

export type Part = "event" | "products" | "storefront";
export const PART_TOOLS: Record<string, Part> = { propose_event: "event", propose_products: "products", propose_storefront: "storefront" };

export const COPILOT_TOOLS = [
  { name: "propose_event", description: "Propose the event: names, description, dates, daily hours, venue, line-up and buying rules.", input_schema: plainToolSchema(strictSchemaOf(eventProposal)) },
  {
    name: "propose_products",
    description: "Propose capacity pools and products (passes, day tickets, add-ons) with price ladders. Call after propose_event succeeded, using its days.",
    input_schema: plainToolSchema(strictSchemaOf(productsProposal)),
  },
  { name: "propose_storefront", description: "Propose the shop: a starting template, colours for light and dark (each a lowercase #rrggbb hex), fonts, corner radius and a tagline.", input_schema: plainToolSchema(strictSchemaOf(storefrontProposal)) },
];

export type Issue = { path: string; code: string; hint?: string };
export type Checked<T> = { ok: true; value: T } | { ok: false; issues: Issue[] };

/** Romanian with comma-below ș and ț (the cedilla forms ş and ţ are a common legacy encoding). */
export function fixDiacritics(s: string): string {
  return s.replace(/ş/g, "ș").replace(/Ş/g, "Ș").replace(/ţ/g, "ț").replace(/Ţ/g, "Ț").normalize("NFC");
}
const fixL10n = (l: { ro: string; en: string }) => ({ ro: fixDiacritics(l.ro.trim()), en: l.en.trim() });

function zodIssues(err: z.ZodError, prefix: string): Issue[] {
  return err.issues.slice(0, 10).map((i) => ({ path: [prefix, ...i.path].filter((x) => x !== "").join("."), code: /^[a-z_]+$/.test(i.message) ? i.message : i.code }));
}

function needLangs(l: { ro: string; en: string }, langs: Locale[], path: string, out: Issue[]) {
  for (const lang of langs) if (!l[lang].trim()) out.push({ path: `${path}.${lang}`, code: "missing_translation", hint: `write the ${lang === "ro" ? "Romanian" : "English"} text` });
}

export type DraftContext = { languages: Locale[]; currency: string; today: string };

/** The event in catalogue terms, once valid. */
export type EventDraft = {
  proposal: EventProposal;
  days: string[];
  startsAt: Date;
  endsAt: Date;
  venue: z.output<typeof venueSchema>;
};

export function checkEvent(raw: unknown, ctx: DraftContext): Checked<EventDraft> {
  const r = eventProposal.safeParse(raw);
  if (!r.success) return { ok: false, issues: zodIssues(r.error, "") };
  const p: EventProposal = { ...r.data, name: fixL10n(r.data.name), description: fixL10n(r.data.description), lineup: r.data.lineup.map((x) => ({ ...x, artist: x.artist.trim(), stage: x.stage.trim() })) };
  const out: Issue[] = [];
  if (!isTimeZone(p.timezone)) out.push({ path: "timezone", code: "timezone_invalid", hint: "use an IANA zone such as Europe/Bucharest" });
  needLangs(p.name, ctx.languages, "name", out);
  needLangs(p.description, ctx.languages, "description", out);
  if (p.first_day <= ctx.today) out.push({ path: "first_day", code: "date_in_past", hint: `the first day must be after ${ctx.today}` });
  if (p.last_day < p.first_day) out.push({ path: "last_day", code: "end_before_start" });
  const days = p.last_day >= p.first_day ? dateRange(p.first_day, p.last_day) : [];
  if (days.length > AI_CAPS.days) out.push({ path: "last_day", code: "too_many_days", hint: `at most ${AI_CAPS.days} days` });
  if (p.min_age !== null && (p.min_age < 1 || p.min_age > 99)) out.push({ path: "min_age", code: "number_invalid", hint: "1 to 99, or null" });
  if (p.max_per_account !== null && (p.max_per_account < 1 || p.max_per_account > AI_CAPS.maxPerAccount)) out.push({ path: "max_per_account", code: "number_invalid", hint: `1 to ${AI_CAPS.maxPerAccount}, or null` });
  const daySet = new Set(days);
  p.lineup.forEach((x, i) => {
    if (!x.artist) out.push({ path: `lineup.${i}.artist`, code: "required" });
    if (!daySet.has(x.day)) out.push({ path: `lineup.${i}.day`, code: "day_not_in_event" });
  });
  const venue = venueSchema.safeParse({ name: p.venue.name.trim(), address: p.venue.address.trim(), lat: null, lng: null, stages: [] });
  if (!venue.success) out.push(...zodIssues(venue.error, "venue"));
  if (out.length || !venue.success) return { ok: false, issues: out };
  const startsAt = dayWindow(p.first_day, p.opens, p.closes, p.timezone).opensAt;
  const endsAt = dayWindow(p.last_day, p.opens, p.closes, p.timezone).closesAt;
  // The catalogue's own event rule (end after start, names, sizes) with a placeholder brand and slug.
  const ev = eventSchema.safeParse({ brandId: "00000000-0000-4000-8000-000000000000", venueId: null, slug: "ai-draft", name: p.name, description: p.description, timezone: p.timezone, startsAt, endsAt });
  if (!ev.success) return { ok: false, issues: zodIssues(ev.error, "") };
  return { ok: true, value: { proposal: p, days, startsAt, endsAt, venue: venue.data } };
}

export type ProductDraft = { key: string; input: ProductInput; poolKeys: string[]; ladder: z.input<typeof ladderSchema>; faceFromMinor: number };
export type PoolDraft = { key: string; name: string; capacity: number; scope: "event" | "day" };
export type ProductsDraft = { pools: PoolDraft[]; products: ProductDraft[] };

export function checkProducts(raw: unknown, ev: EventDraft | null, ctx: DraftContext): Checked<ProductsDraft> {
  if (!ev) return { ok: false, issues: [{ path: "", code: "event_first", hint: "call propose_event first and fix its errors" }] };
  const r = productsProposal.safeParse(raw);
  if (!r.success) return { ok: false, issues: zodIssues(r.error, "") };
  const out: Issue[] = [];
  const tz = ev.proposal.timezone;
  const daySet = new Set(ev.days);
  const pools = new Map<string, PoolDraft>();
  if (!r.data.pools.length) out.push({ path: "pools", code: "required", hint: "at least one capacity pool" });
  r.data.pools.forEach((p, i) => {
    if (pools.has(p.key)) out.push({ path: `pools.${i}.key`, code: "duplicate" });
    const parsed = poolSchema.safeParse({ name: p.name.trim(), capacity: p.capacity, scope: p.scope });
    if (!parsed.success) out.push(...zodIssues(parsed.error, `pools.${i}`));
    if (p.capacity < 1 || p.capacity > AI_CAPS.poolCapacity) out.push({ path: `pools.${i}.capacity`, code: "capacity_range", hint: `1 to ${AI_CAPS.poolCapacity.toLocaleString("en")} per pool` });
    pools.set(p.key, { key: p.key, name: p.name.trim(), capacity: p.capacity, scope: p.scope });
  });
  if (!r.data.products.length) out.push({ path: "products", code: "required", hint: "at least one ticket product" });
  if (r.data.products.length && r.data.products.every((p) => p.type === "add_on")) out.push({ path: "products", code: "ticket_required", hint: "add-ons need at least one ticket" });
  const keys = new Set<string>();
  const products: ProductDraft[] = [];
  r.data.products.forEach((p, i) => {
    const at = `products.${i}`;
    if (keys.has(p.key)) out.push({ path: `${at}.key`, code: "duplicate" });
    keys.add(p.key);
    const name = fixL10n(p.name);
    needLangs(name, ctx.languages, `${at}.name`, out);
    if (!p.pool_keys.length) out.push({ path: `${at}.pool_keys`, code: "required" });
    for (const k of p.pool_keys) {
      const pool = pools.get(k);
      if (!pool) out.push({ path: `${at}.pool_keys`, code: "pool_not_found", hint: `no pool with key "${k}"` });
      else if (p.type !== "day_ticket" && pool.scope !== "event") out.push({ path: `${at}.pool_keys`, code: "pool_scope_invalid", hint: "passes and add-ons draw on event pools" });
    }
    if (p.max_per_order < 1 || p.max_per_order > AI_CAPS.maxPerOrder) out.push({ path: `${at}.max_per_order`, code: "number_invalid", hint: `1 to ${AI_CAPS.maxPerOrder}` });
    if (p.type === "day_ticket" && p.day !== null && !daySet.has(p.day)) out.push({ path: `${at}.day`, code: "day_not_in_event" });
    // Ladder: the catalogue's rule (thresholds rise, one mode) plus prices that never fall.
    const steps = p.ladder.steps;
    if (!steps.length) out.push({ path: `${at}.ladder`, code: "ladder_empty" });
    steps.forEach((s, j) => {
      if (s.price_minor < 0 || s.price_minor > AI_CAPS.priceMinor) out.push({ path: `${at}.ladder.steps.${j}.price_minor`, code: "price_invalid", hint: `0 to ${AI_CAPS.priceMinor} minor units` });
      if (j > 0 && s.price_minor < steps[j - 1].price_minor) out.push({ path: `${at}.ladder.steps.${j}.price_minor`, code: "ladder_price_falls", hint: "each step costs at least as much as the one before" });
      if (j > 0 && p.ladder.mode === "by_date" && s.from_day && (s.from_day <= ctx.today || s.from_day > ev.proposal.last_day))
        out.push({ path: `${at}.ladder.steps.${j}.from_day`, code: "step_date_invalid", hint: `between ${ctx.today} and ${ev.proposal.last_day}` });
    });
    const ladder = {
      mode: p.ladder.mode,
      steps: steps.map((s, j) => ({
        fromAt: j > 0 && p.ladder.mode === "by_date" && s.from_day ? zonedToUtc(`${s.from_day}T00:00`, tz) : null,
        afterSold: j > 0 && p.ladder.mode === "by_sales" ? s.after_sold : null,
        priceMinor: s.price_minor,
      })),
    };
    const lr = ladderSchema.safeParse(ladder);
    if (!lr.success) out.push(...zodIssues(lr.error, `${at}.ladder`));
    const config =
      p.type === "pass" ? { zone: (p.zone ?? "").trim() || "General", days: ev.days } : p.type === "day_ticket" ? { day: p.day } : { requires: "any_ticket" as const };
    const input = { type: p.type, config, name, perks: p.perks.map(fixL10n).filter((x) => x.ro || x.en), maxPerOrder: p.max_per_order, sort: i * 10 } as ProductInput;
    const pr = productSchema.safeParse(input);
    if (!pr.success) out.push(...zodIssues(pr.error, at));
    products.push({ key: p.key, input, poolKeys: p.pool_keys, ladder, faceFromMinor: steps[0]?.price_minor ?? 0 });
  });
  if (out.length) return { ok: false, issues: out.slice(0, 20) };
  return { ok: true, value: { pools: [...pools.values()], products } };
}

export type StorefrontDraft = { template: TemplateId; tokens: Omit<Tokens, "logo">; tagline: { ro: string; en: string } };

export function checkStorefront(raw: unknown, ctx: DraftContext): Checked<StorefrontDraft> {
  const r = storefrontProposal.safeParse(raw);
  if (!r.success) return { ok: false, issues: zodIssues(r.error, "") };
  const p = r.data;
  const tokens = { mode: p.mode, light: p.light, dark: p.dark, fontHeading: p.font_heading, fontBody: p.font_body, radius: p.radius };
  const out: Issue[] = [];
  const t = tokensSchema.safeParse({ ...tokens, logo: "" });
  if (!t.success) out.push(...zodIssues(t.error, ""));
  for (const f of contrastFailures(tokens)) {
    out.push({
      path: `${f.scheme}.${f.fix}`,
      code: "contrast_too_low",
      hint: `${f.fg} on ${f.bg}${f.over ? ` over a ${f.over}` : ""} is ${f.ratio}:1, needs ${f.min}:1${f.suggestion ? `; ${f.fix} ${f.suggestion} passes` : ""}`,
    });
  }
  const tagline = fixL10n(p.tagline);
  needLangs(tagline, ctx.languages, "tagline", out);
  if (out.length) return { ok: false, issues: out.slice(0, 20) };
  return { ok: true, value: { template: p.template_id, tokens, tagline } };
}

/** Today in the organiser's zone (for "in the future" checks). */
export function todayIn(tz: string, now = new Date()): string {
  return localDate(now, isTimeZone(tz) ? tz : "Europe/Bucharest");
}
