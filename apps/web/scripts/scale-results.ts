// Builds apps/web/content/scale-results.json from the raw k6 results in load/results/ (step 12,
// scale-proof "Results recorded with their method"). The page shows only numbers from this file,
// and tests/unit/scale-results.test.ts checks the file equals a fresh build from the raw results.
//
//   npx tsx apps/web/scripts/scale-results.ts          write the file
//   npx tsx apps/web/scripts/scale-results.ts --check  fail when the file is stale
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";

type Metric = { type: string; values: Record<string, number>; thresholds?: Record<string, boolean> };
type Raw = {
  scenario: string;
  started: string;
  params: string;
  events?: string;
  setup: { commit: string; image: string; chart: string; replicas: { core: number; gateway: number }; node: string; limits: Record<string, string>; database: string; providers: string };
  k6: { duration_ms: number; metrics: Record<string, Metric> };
  extra: Record<string, unknown> | null;
  db_before?: Record<string, number> | null;
  db?: Record<string, number> | null;
  counters?: { before: Record<string, number | null>; after: Record<string, number | null> };
  samples?: { t: number; cpu_m: Record<string, number>; redis_ops: number | null }[];
};

const round = (x: number, d = 0) => (Number.isFinite(x) ? Math.round(x * 10 ** d) / 10 ** d : null);

function param(raw: Raw, key: string, dflt: string): string {
  const m = new RegExp(`(?:^|\\s)${key}=(\\S+)`).exec(raw.params);
  return m ? m[1] : dflt;
}

/** The setup a result ran with, as shown next to its numbers. */
export function setupOf(raw: Raw, file: string) {
  return {
    file,
    date: raw.started.slice(0, 10),
    commit: raw.setup.commit.slice(0, 7),
    image: raw.setup.image.replace(/^.*:/, "").slice(0, 7),
    node: raw.setup.node,
    replicas: raw.setup.replicas,
    limits: raw.setup.limits,
    database: raw.setup.database,
    providers: raw.setup.providers,
  };
}

/** Steps of a stepped run, each with whether every threshold tagged with it passed. */
export function stepsOf(raw: Raw): number[] {
  const rates = new Set<number>();
  for (const k of Object.keys(raw.k6.metrics)) {
    const m = /\{(?:.*,)?step:(\d+)[,}]/.exec(k);
    if (m) rates.add(Number(m[1]));
  }
  return [...rates].sort((a, b) => a - b);
}

function stepPassed(raw: Raw, r: number): boolean {
  return Object.entries(raw.k6.metrics)
    .filter(([k]) => new RegExp(`[{,](step:${r}|scenario:step_${r})[,}]`).test(k))
    .every(([, m]) => Object.values(m.thresholds ?? {}).every(Boolean));
}

const val = (raw: Raw, key: string, stat: string) => raw.k6.metrics[key]?.values?.[stat];

/** A step's reached rate, or null for a run recorded before the rate was reported. */
const perSecond = (count: number | undefined, seconds: number, d: number) => (count == null ? null : round(count / seconds, d));

function delta(raw: Raw, key: string): number | null {
  const a = raw.counters?.after?.[key];
  const b = raw.counters?.before?.[key];
  return a != null && b != null ? a - b : null;
}

/** The highest step that passed, when every step below it passed too. */
function maxPassing(steps: { rate: number; passed: boolean }[]): number | null {
  let best: number | null = null;
  for (const s of steps) {
    if (!s.passed) break;
    best = s.rate;
  }
  return best;
}

export function gatewayOf(raw: Raw, file: string) {
  const seconds = Number(param(raw, "STEP_SECONDS", "30"));
  const steps = stepsOf(raw).map((rate) => ({
    rate,
    reached: perSecond(val(raw, `http_reqs{step:${rate}}`, "count"), seconds, 0),
    p95: round(val(raw, `http_req_duration{step:${rate}}`, "p(95)"), 1),
    joinP95: round(val(raw, `join_ms{step:${rate}}`, "p(95)"), 1),
    statusP95: round(val(raw, `status_ms{step:${rate}}`, "p(95)"), 1),
    errorRate: round(val(raw, `queue_errors{step:${rate}}`, "rate") ?? 0, 4),
    passed: stepPassed(raw, rate),
  }));
  const commands = delta(raw, "redis_commands");
  const redisCpu = delta(raw, "redis_cpu_usec");
  const requests = val(raw, "http_reqs", "count");
  return {
    ...setupOf(raw, file),
    stepSeconds: seconds,
    steps,
    maxPerPod: maxPassing(steps),
    redisCommandsPerRequest: commands && requests ? round(commands / requests, 1) : null,
    redisCommandsPerCpuSecond: commands && redisCpu ? round(commands / (redisCpu / 1e6)) : null,
  };
}

export function checkoutOf(raw: Raw, file: string) {
  const seconds = Number(param(raw, "STEP_SECONDS", "30"));
  const steps = stepsOf(raw).map((rate) => ({
    rate,
    reached: perSecond(val(raw, `orders_paid{step:${rate}}`, "count"), seconds, 1),
    holdP95: round(val(raw, `http_req_duration{step:${rate},name:hold}`, "p(95)"), 1),
    payP95: round(val(raw, `http_req_duration{step:${rate},name:pay}`, "p(95)"), 1),
    orderP95: round(val(raw, `order_ms{step:${rate}}`, "p(95)")),
    paidShare: round(val(raw, `order_ok{step:${rate}}`, "rate") ?? 0, 4),
    passed: stepPassed(raw, rate),
  }));
  const paid = (raw.db?.orders_paid ?? 0) - (raw.db_before?.orders_paid ?? 0);
  const pgCpu = delta(raw, "pg_cpu_usec");
  const perOrder = val(raw, "requests_per_order", "avg") ?? 0;
  const extra = (raw.extra ?? {}) as { charges_succeeded?: { a: number; b: number } };
  const charges = extra.charges_succeeded ? extra.charges_succeeded.a + extra.charges_succeeded.b : null;
  return {
    ...setupOf(raw, file),
    stepSeconds: seconds,
    steps,
    maxPerPod: maxPassing(steps),
    // Every request but the provider's page goes to the core.
    coreRequestsPerOrder: round(perOrder - 1, 1),
    ordersPaid: paid,
    chargesSucceeded: charges,
    doubleCharges: raw.db?.orders_with_two_successful_charges ?? null,
    paidOrdersPerDatabaseCpuSecond: pgCpu ? round(paid / (pgCpu / 1e6), 1) : null,
  };
}

export function failoverOf(raw: Raw, file: string) {
  const extra = (raw.extra ?? {}) as { charges_succeeded?: { a: number; b: number }; failures_at_a?: number };
  const phases = ["before", "switch", "after"].map((phase) => ({
    phase,
    payP95: round(val(raw, `http_req_duration{phase:${phase},name:pay}`, "p(95)"), 1),
    orderP95: round(val(raw, `order_ms{phase:${phase}}`, "p(95)")),
    paidShare: round(val(raw, `order_ok{phase:${phase}}`, "rate") ?? 0, 4),
  }));
  const paid = (raw.db?.orders_paid ?? 0) - (raw.db_before?.orders_paid ?? 0);
  const charges = extra.charges_succeeded ? extra.charges_succeeded.a + extra.charges_succeeded.b : null;
  return {
    ...setupOf(raw, file),
    rate: Number(param(raw, "RATE", "40")),
    failAt: Number(param(raw, "AT", "60")),
    duration: Number(param(raw, "DURATION", "180")),
    phases,
    ordersPaid: paid,
    paidAtA: round(val(raw, "orders_paid_a", "count") ?? 0),
    paidAtB: round(val(raw, "orders_paid_b", "count") ?? 0),
    chargesSucceeded: charges,
    failovers: (raw.db?.failovers ?? 0) - (raw.db_before?.failovers ?? 0),
    doubleCharges: raw.db?.orders_with_two_successful_charges ?? null,
    paidShare: round(val(raw, "order_ok", "rate") ?? 0, 4),
  };
}

/** The checkout run with the core's autoscaler on: ready core pods over time (sampled every 10 s). */
export function autoscaleOf(raw: Raw, file: string) {
  const samples = (raw.samples ?? []) as { t: number; ready?: { core: number } }[];
  const timeline = samples.filter((s) => s.ready).map((s) => ({ t: s.t, pods: s.ready!.core }));
  const firstAt = (n: number) => timeline.find((s) => s.pods >= n)?.t ?? null;
  return {
    ...setupOf(raw, file),
    params: raw.params,
    timeline,
    startPods: timeline[0]?.pods ?? null,
    maxPods: Math.max(0, ...timeline.map((s) => s.pods)),
    secondsToTwo: firstAt(2),
    secondsToThree: firstAt(3),
    paidShare: round(val(raw, "order_ok", "rate") ?? 0, 4),
  };
}

export type Index = Record<"gateway" | "checkout" | "checkoutTwoPods" | "failover" | "databaseDisk" | "autoscale" | "rehearsal", string>;

export function build(root: string) {
  const dir = path.join(root, "load/results");
  const index = JSON.parse(readFileSync(path.join(dir, "index.json"), "utf8")) as Index;
  const read = (f: string) => JSON.parse(readFileSync(path.join(dir, f), "utf8"));
  return {
    note: "Generated by apps/web/scripts/scale-results.ts from load/results/; never edited by hand.",
    gateway: gatewayOf(read(index.gateway), index.gateway),
    checkout: checkoutOf(read(index.checkout), index.checkout),
    checkoutTwoPods: checkoutOf(read(index.checkoutTwoPods), index.checkoutTwoPods),
    databaseDisk: checkoutOf(read(index.databaseDisk), index.databaseDisk),
    failover: failoverOf(read(index.failover), index.failover),
    autoscale: autoscaleOf(read(index.autoscale), index.autoscale),
    rehearsal: { ...read(index.rehearsal), file: index.rehearsal },
  };
}

function main() {
  const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../../..");
  const out = path.join(root, "apps/web/content/scale-results.json");
  const text = JSON.stringify(build(root), null, 2) + "\n";
  if (process.argv.includes("--check")) {
    if (!existsSync(out) || readFileSync(out, "utf8") !== text) {
      console.error("apps/web/content/scale-results.json is stale: run npx tsx apps/web/scripts/scale-results.ts");
      process.exit(1);
    }
    return;
  }
  writeFileSync(out, text);
  console.log(`wrote ${path.relative(root, out)}`);
}

if (process.argv[1] && path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname)) main();
