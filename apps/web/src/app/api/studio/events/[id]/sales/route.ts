// The Studio's live sales figures (step 10, organiser-dashboard): the Sales and Promoters screens
// ask every 2 seconds while they are open (at most one update a second each); the core answers
// from the sales roll-up, which the worker keeps current from the event stream. Signed-in
// organiser members only, for their own organiser's events (the core checks the event is theirs).
import { NextResponse } from "next/server";
import { organiserCore } from "@/lib/checkout/studio-core";
import { requireActive } from "@/lib/studio/context";
import type { SalesSummary } from "@/lib/growth/types";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export async function GET(req: Request, { params }: { params: Promise<{ id: string }> }) {
  const headers = { "Cache-Control": "private, no-store" };
  const { id } = await params;
  if (!UUID.test(id)) return NextResponse.json({ code: "not_found" }, { status: 404, headers });
  try {
    await requireActive();
  } catch {
    return NextResponse.json({ code: "signed_out" }, { status: 401, headers });
  }
  const u = new URL(req.url).searchParams;
  const q = new URLSearchParams();
  if (u.get("simulated") === "1") q.set("simulated", "true");
  // The leaderboard's poll reads only the totals and the promoters (step 10 review).
  if (u.get("view") === "leaderboard") q.set("view", "leaderboard");
  const r = await organiserCore<SalesSummary>("GET", `/v1/organiser/events/${id}/sales-summary${q.size ? `?${q}` : ""}`);
  if (!r.ok) return NextResponse.json({ code: r.code }, { status: r.status === 404 || r.status === 403 ? r.status : 503, headers });
  return NextResponse.json(r.data, { headers });
}
