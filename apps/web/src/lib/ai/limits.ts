// AI rate limits and daily cost budgets (step 11, design D5), counted in Postgres so every function
// instance shares them (control.ai_rate, one row per bucket and window). A limit check counts first
// and refuses when the count is over, in one statement (no read-then-write race). Budgets add each
// call's cost after the call and refuse new calls once the day's total is over; any failure to
// count fails closed. Addresses are stored only as keyed hashes; old windows are deleted as they pass.
import { createHmac } from "node:crypto";
import type { ClientBase } from "pg";
import { authSecret } from "../env";
import { dailyBudgets, type AiFeature } from "./config";

export type LimitResult = { ok: true } | { ok: false; retryAt: Date };

const BUCKET = /^[a-z_]+:[A-Za-z0-9:_-]{1,120}$/;

function windowStart(now: Date, seconds: number): Date {
  const ms = seconds * 1000;
  return new Date(Math.floor(now.getTime() / ms) * ms);
}

/** Counts one use of `bucket` in the current fixed window; refuses when the count would pass `max`. */
export async function hit(c: ClientBase, bucket: string, [max, seconds]: readonly [number, number], now = new Date()): Promise<LimitResult> {
  if (!BUCKET.test(bucket)) throw new Error("ai limits: bad bucket");
  const start = windowStart(now, seconds);
  const r = await c.query<{ count: string }>(
    `insert into control.ai_rate (bucket, window_start, count) values ($1, $2, 1)
     on conflict (bucket, window_start) do update set count = control.ai_rate.count + 1
     returning count`,
    [bucket, start],
  );
  // Housekeeping, bounded: a few passed windows at a time.
  if (Math.random() < 0.05) await c.query("delete from control.ai_rate where ctid in (select ctid from control.ai_rate where window_start < $1 limit 200)", [new Date(now.getTime() - 2 * 86400_000)]);
  if (Number(r.rows[0].count) > max) return { ok: false, retryAt: new Date(start.getTime() + seconds * 1000) };
  return { ok: true };
}

/** Takes one use back (a run refused by a later limit should not count against an earlier one). */
export async function unhit(c: ClientBase, bucket: string, seconds: number, now = new Date()): Promise<void> {
  await c.query("update control.ai_rate set count = greatest(count - 1, 0) where bucket = $1 and window_start = $2", [bucket, windowStart(now, seconds)]);
}

const DAY = 86400;

const platformBucket = (f: AiFeature) => `budget_${f}:platform`;
const orgBucket = (f: AiFeature, organiserId: string) => `budget_${f}:org:${organiserId}`;

function dayBuckets(f: AiFeature, organiserId: string | null): string[] {
  return [platformBucket(f), ...(organiserId ? [orgBucket(f, organiserId)] : [])];
}

/** Whether the day's spend on this feature is still under its platform budget (and the organiser's). */
export async function budgetOpen(c: ClientBase, feature: AiFeature, organiserId: string | null, now = new Date()): Promise<LimitResult> {
  const b = dailyBudgets(feature);
  const start = windowStart(now, DAY);
  const r = await c.query<{ bucket: string; count: string }>("select bucket, count from control.ai_rate where bucket = any($1) and window_start = $2", [dayBuckets(feature, organiserId), start]);
  const spent = (bucket: string) => Number(r.rows.find((x) => x.bucket === bucket)?.count ?? 0);
  const over = spent(platformBucket(feature)) >= b.platform || (organiserId !== null && spent(orgBucket(feature, organiserId)) >= b.organiser);
  return over ? { ok: false, retryAt: new Date(start.getTime() + DAY * 1000) } : { ok: true };
}

/** Adds a call's cost (micro-dollars) to the day's platform and organiser totals of the feature. */
export async function spend(c: ClientBase, feature: AiFeature, organiserId: string | null, micros: number, now = new Date()): Promise<void> {
  if (!(micros > 0)) return;
  const start = windowStart(now, DAY);
  for (const bucket of dayBuckets(feature, organiserId)) {
    await c.query(
      `insert into control.ai_rate (bucket, window_start, count) values ($1, $2, $3)
       on conflict (bucket, window_start) do update set count = control.ai_rate.count + excluded.count`,
      [bucket, start, Math.ceil(micros)],
    );
  }
}

/** The client address from the platform's forwarding header (Vercel sets x-forwarded-for), IPv6 by /64. */
export function clientAddress(h: Headers): string {
  const raw = (h.get("x-forwarded-for") ?? "").split(",")[0].trim() || h.get("x-real-ip") || "unknown";
  if (raw.includes(":")) return raw.split(":").slice(0, 4).join(":") + "::/64";
  return raw;
}

/** A keyed hash of an address: buckets never hold an address in clear. */
export function addressKey(address: string): string {
  return createHmac("sha256", authSecret()).update(`ai-rate:${address}`).digest("base64url").slice(0, 32);
}
