// The marketplace's data (step 10, A4 Thin): the published events of every organiser that has not
// switched marketplace listing off, read through the one cross-organiser function
// (control.marketplace_events: no drafts, no hidden products, no organiser amounts). Cached for
// this deployment and refreshed by every publish (tag "marketplace") and at most every 5 minutes.
import "server-only";
import { unstable_cache } from "next/cache";
import { getAppPool } from "../db/pool";
import { withTx } from "../db/tx";
import type { PublicSnapshot } from "../storefront/published";

export type MarketplaceEntry = { eventId: string; brandSlug: string; brandName: string; organiserName: string; isSample: boolean; snapshot: PublicSnapshot };

const DEPLOYMENT = process.env.VERCEL_DEPLOYMENT_ID || process.env.VERCEL_GIT_COMMIT_SHA || "local";

/** Events per marketplace page. */
export const MARKETPLACE_PAGE = 30;

export async function loadMarketplace(page: number): Promise<MarketplaceEntry[]> {
  const p = Math.min(Math.max(Math.floor(page) || 1, 1), 300);
  const r = await withTx(getAppPool(), {}, (c) =>
    c.query<{ event_id: string; brand_slug: string; brand_name: string; organiser_name: string; is_sample: boolean; document: PublicSnapshot }>(
      "select event_id::text, brand_slug, brand_name, organiser_name, is_sample, document from control.marketplace_events($1, $2)",
      [MARKETPLACE_PAGE + 1, (p - 1) * MARKETPLACE_PAGE],
    ),
  );
  return r.rows.map((x) => ({ eventId: x.event_id, brandSlug: x.brand_slug, brandName: x.brand_name, organiserName: x.organiser_name, isSample: x.is_sample, snapshot: x.document }));
}

export const getMarketplace = unstable_cache(loadMarketplace, [DEPLOYMENT, "marketplace"], { tags: ["marketplace"], revalidate: 300 });
