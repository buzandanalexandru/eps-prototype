// Saving a copilot draft (step 11, design D3, D4): every part in the caller's one transaction,
// scoped to the signed-in organiser (row-level security and composite foreign keys keep it there),
// through the catalogue's and the builder's own functions. The event stays a draft; the storefront
// changes only in its draft (a brand without a storefront gets the themed template; an existing
// storefront, published or a hand-built draft, keeps its look and only gets the event's page, under
// a revision check); the published version is never touched. The catalogue's readiness check runs on the result, so an AI draft is publishable by the
// same rules as a hand-built one; any problem rolls the whole draft back (the caller's transaction).
import { randomBytes } from "node:crypto";
import type { ClientBase } from "pg";
import {
  addLineupSlot,
  createEvent,
  createPool,
  createProduct,
  createVenue,
  listDays,
  loadEventGraph,
  pricingContext,
  setDays,
  setLadder,
  setProductPools,
  setRules,
} from "../../catalogue/domain";
import { eventReadiness } from "../../catalogue/readiness";
import { DomainError, fromPgError } from "../../errors";
import { CURRENT_ORG, getBrand } from "../../organisers/domain";
import { suggestSlug } from "../../organisers/slugs";
import { feeBreakdown } from "../../pricing/fees";
import { ensureStorefront, getStorefrontByBrand, validateForSave } from "../../storefront/domain";
import { LIMITS, type Page, type StorefrontDocument } from "../../storefront/schema";
import { buildTemplate } from "../../storefront/templates";
import type { Issue, Part } from "./proposal";
import type { Drafts } from "./run";

export class DraftRefused extends Error {
  constructor(readonly issues: Partial<Record<Part, Issue[]>>) {
    super("draft_refused");
  }
}

export type DraftSummary = {
  eventId: string;
  eventSlug: string;
  storefront: "replaced" | "event_page_added";
  currency: string;
  feePolicy: string;
  products: { name: { ro: string; en: string }; faceMinor: number; allInMinor: number }[];
};

function eventSlug(name: { ro: string; en: string }): string {
  const base = suggestSlug(name.en || name.ro).slice(0, 40).replace(/-+$/, "") || "event";
  return `${base.length >= 2 ? base : "event"}-${randomBytes(3).toString("hex")}`;
}

function withTagline(page: Page, tagline: { ro: string; en: string }): Page {
  return { ...page, sections: page.sections.map((s) => (s.type === "hero" ? { ...s, settings: { ...s.settings, subheading: tagline } } : s)) };
}

/** Writes the draft; throws DraftRefused (the caller rolls back) when the catalogue or builder refuses it. */
export async function saveCopilotDraft(
  c: ClientBase,
  p: { brandId: string; userId: string; brief: string; model: string; demo: boolean; drafts: Drafts },
): Promise<DraftSummary> {
  const { event: ev, products, storefront } = p.drafts;
  const brand = await getBrand(c, p.brandId);
  if (!brand) throw new DomainError("not_found", "brandId");
  const refuse = (part: Part, issues: Issue[]): never => {
    throw new DraftRefused({ [part]: issues });
  };
  const step = async <T>(part: Part, path: string, fn: () => Promise<T>): Promise<T> => {
    try {
      return await fn();
    } catch (err) {
      const d = err instanceof DomainError ? err : fromPgError(err);
      if (!d) throw err;
      return refuse(part, [{ path: d.field ? `${path}.${d.field}` : path, code: d.code }]);
    }
  };

  // The event, its venue, days, rules and line-up.
  const venue = await step("event", "venue", () => createVenue(c, ev.venue));
  const created = await step("event", "", () =>
    createEvent(c, {
      brandId: brand.id,
      venueId: venue.id,
      slug: eventSlug(ev.proposal.name),
      name: ev.proposal.name,
      description: ev.proposal.description,
      timezone: ev.proposal.timezone,
      startsAt: ev.startsAt,
      endsAt: ev.endsAt,
    }),
  );
  await step("event", "days", () => setDays(c, created.id, ev.days.map((day) => ({ day, opens: ev.proposal.opens, closes: ev.proposal.closes }))));
  await step("event", "", () => setRules(c, created.id, { minAge: ev.proposal.min_age, consentUnderAge: null, maxPerAccount: ev.proposal.max_per_account }));
  const dayIds = new Map((await listDays(c, created.id)).map((d) => [d.day, d.id]));
  for (const [i, x] of ev.proposal.lineup.entries()) {
    await step("event", `lineup.${i}`, () => addLineupSlot(c, created.id, { dayId: dayIds.get(x.day) ?? "", artist: x.artist, stage: x.stage, starts: x.starts, sort: i }));
  }

  // Pools and products with their ladders.
  const poolIds = new Map<string, string>();
  for (const [i, pool] of products.pools.entries()) {
    const row = await step("products", `pools.${i}`, () => createPool(c, created.id, { name: pool.name, capacity: pool.capacity, scope: pool.scope }));
    poolIds.set(pool.key, row.id);
  }
  for (const [i, prod] of products.products.entries()) {
    const at = `products.${i}`;
    const row = await step("products", at, () => createProduct(c, created.id, prod.input));
    await step("products", `${at}.pool_keys`, () => setProductPools(c, row.id, prod.poolKeys.map((k) => poolIds.get(k)!)));
    await step("products", `${at}.ladder`, () => setLadder(c, row.id, prod.ladder));
  }

  // The same readiness check a hand-built draft must pass before publishing.
  const graph = await loadEventGraph(c, created.id);
  if (!graph) throw new DomainError("not_found");
  const problems = eventReadiness(graph);
  if (problems.length) {
    const byPart: Partial<Record<Part, Issue[]>> = {};
    for (const pr of problems) {
      const part: Part = pr.target.kind === "event" && pr.code !== "no_products" ? "event" : "products";
      (byPart[part] ??= []).push({ path: pr.field ?? "", code: pr.code, hint: pr.detail });
    }
    throw new DraftRefused(byPart);
  }

  // The storefront draft: a brand with no storefront yet gets the themed template; an existing one
  // (published or a hand-built draft) keeps its look and content, and only gets the event's page.
  const evRef = { id: created.id, slug: created.slug, name: created.name };
  const fresh = buildTemplate(storefront.template, { brandName: brand.name, languages: brand.languages, event: evRef });
  const sf = await getStorefrontByBrand(c, brand.id);
  let doc: StorefrontDocument;
  let mode: DraftSummary["storefront"];
  if (!sf) {
    doc = { ...fresh, tokens: { ...storefront.tokens, logo: "" }, pages: fresh.pages.map((pg) => withTagline(pg, storefront.tagline)) };
    mode = "replaced";
  } else {
    const page = fresh.pages.find((pg) => pg.kind === "event");
    if (!page) throw new DomainError("invalid");
    if (sf.document.pages.length >= LIMITS.pages) refuse("storefront", [{ path: "pages", code: "too_many_pages", hint: "the shop already has the most pages" }]);
    doc = { ...sf.document, pages: [...sf.document.pages, withTagline(page, storefront.tagline)] };
    mode = "event_page_added";
  }
  const valid = await step("storefront", "", () => validateForSave(c, brand.id, doc));
  if (!sf) await step("storefront", "", () => ensureStorefront(c, brand.id, p.userId, { document: valid, source: "ai" }));
  else {
    // Only over the draft revision read above: a builder save in between is a conflict, never overwritten.
    const r = await step("storefront", "", () =>
      c.query(
        `update control.storefront_versions set document = $2, revision = revision + 1, source = 'ai', updated_at = now()
         where storefront_id = $1 and state = 'draft' and revision = $3`,
        [sf.id, JSON.stringify(valid), sf.draft_revision],
      ),
    );
    if (r.rowCount !== 1) throw new DomainError("draft_conflict");
  }

  await step("event", "", () =>
    c.query(`insert into control.ai_drafts (organiser_id, event_id, brief, model, demo, storefront, created_by) values (${CURRENT_ORG}, $1, $2, $3, $4, $5, $6)`, [
      created.id,
      p.brief,
      p.model.slice(0, 80),
      p.demo,
      mode,
      p.userId,
    ]),
  );

  // All-in prices by the organiser's fee policy, computed by the platform (never by the model).
  const pricing = await pricingContext(c, created);
  return {
    eventId: created.id,
    eventSlug: created.slug,
    storefront: mode,
    currency: pricing.currency,
    feePolicy: pricing.policy,
    products: products.products.map((x) => ({
      name: x.input.name as { ro: string; en: string },
      faceMinor: x.faceFromMinor,
      allInMinor: feeBreakdown(x.faceFromMinor, pricing.policy, pricing.fee).allInMinor,
    })),
  };
}

export type AiDraftRow = { event_id: string; model: string; demo: boolean; created_at: Date };

/** The copilot's mark on an event (the "AI draft" banner), or null. */
export async function aiDraftOf(c: ClientBase, eventId: string): Promise<AiDraftRow | null> {
  const r = await c.query<AiDraftRow>("select event_id::text, model, demo, created_at from control.ai_drafts where event_id = $1", [eventId]);
  return r.rows[0] ?? null;
}
