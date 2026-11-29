// One part of the audience export (step 10, audience spec): at most 2,000 buyers per part, so every
// answer stays far under the host's response limit; the next part's cursor is in X-EPS-Next. The
// core audits each part (who, when, which scope) and refuses "every buyer" to anyone but the owner.
import { NextResponse } from "next/server";
import { organiserCore } from "@/lib/checkout/studio-core";
import { audienceCsv } from "@/lib/growth/csv";
import type { AudiencePage } from "@/lib/growth/types";
import { sameOrigin } from "@/lib/storefront/access";
import { requireActive } from "@/lib/studio/context";

export async function GET(req: Request) {
  const headers = { "Cache-Control": "private, no-store" };
  if (!sameOrigin(req)) return NextResponse.json({ code: "forbidden" }, { status: 403, headers });
  let s;
  try {
    s = await requireActive();
  } catch {
    return NextResponse.json({ code: "signed_out" }, { status: 401, headers });
  }
  const u = new URL(req.url);
  const scope = u.searchParams.get("scope") === "all" ? "all" : "consenting";
  const page = Math.min(Math.max(Number(u.searchParams.get("page")) || 1, 1), 10000);
  const after = (u.searchParams.get("after") ?? "").slice(0, 200);
  const r = await organiserCore<AudiencePage>("POST", "/v1/organiser/audience/exports", { scope, page, ...(after ? { after } : {}) });
  if (!r.ok) return NextResponse.json({ code: r.code }, { status: r.status === 403 ? 403 : 503, headers });
  const name = `audience-${s.active.slug}-${scope}-part${page}.csv`;
  return new NextResponse(audienceCsv(r.data.buyers), {
    headers: {
      ...headers,
      "Content-Type": "text/csv; charset=utf-8",
      "Content-Disposition": `attachment; filename="${name.replace(/[^A-Za-z0-9._-]/g, "")}"`,
      "X-EPS-Next": r.data.next ? encodeURIComponent(r.data.next) : "",
      "X-EPS-Rows": String(r.data.buyers.length),
    },
  });
}
