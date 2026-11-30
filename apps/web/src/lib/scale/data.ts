// What /scale shows: the generated results (content/scale-results.json, built from load/results/),
// the test roll-up (content/test-rollup.json) and the maths with its stated assumptions.
import raw from "../../../content/scale-results.json";
import rollupRaw from "../../../content/test-rollup.json";
import type { build } from "../../../scripts/scale-results";
import type { Counts, Suite } from "../../../scripts/spec-coverage";
import { scaleMaths, type MathsInput } from "./maths";

type Rehearsal = {
  file: string;
  date: string;
  clients: number;
  fans: number;
  bots: number;
  ticketsSold: number;
  paidShareOfPayPressed: number;
  failovers: number;
  botsFlagged: number;
  fansFlagged: number;
  requestsPerSecondAverage: number;
  requestsPerSecondPeak: number;
};
export type ScaleResults = Omit<ReturnType<typeof build>, "rehearsal"> & { rehearsal: Rehearsal };
export const results = raw as unknown as ScaleResults;
export const rollup = rollupRaw as unknown as Omit<Counts, "byKind"> & { byKind: Counts["byKind"]; suites: Record<string, Suite & { at: string }> };

/** Assumptions of the maths, all shown on the page. */
export const ASSUMPTIONS = {
  fans: 100_000,
  windowSeconds: 600,
  peakFactor: 2,
  headroom: 0.6,
  // The waiting room asks fans in line to poll every 7 to 13 s (services/internal/queue).
  pollSeconds: 10,
  joinBurstSeconds: 30,
  // The simulator's default bot share, as in the production rehearsal (100 of 1,000 clients).
  botShare: 0.1,
  // One Postgres primary is assumed to grow to at most this many CPUs.
  databaseMaxCpus: 8,
  // DigitalOcean's list price of the node size the pool uses, and the pool's autoscaling range.
  node: { size: "s-2vcpu-4gb", allocatableCpus: 1.9, pricePerMonth: 24, min: 2, max: 4 },
} as const;

type Results = ScaleResults;

/** The maths inputs from the measured results; null where a measurement is missing. */
export function mathsInput(r: Results = results): MathsInput | null {
  const core = r.checkout.maxPerPod;
  const gw = r.gateway.maxPerPod;
  const perReq = r.gateway.redisCommandsPerRequest;
  const perCpu = r.gateway.redisCommandsPerCpuSecond;
  const db = r.checkout.paidOrdersPerDatabaseCpuSecond;
  if (!core || !gw || !perReq || !perCpu || !db || !r.checkout.coreRequestsPerOrder) return null;
  return {
    fans: ASSUMPTIONS.fans,
    windowSeconds: ASSUMPTIONS.windowSeconds,
    peakFactor: ASSUMPTIONS.peakFactor,
    headroom: ASSUMPTIONS.headroom,
    pollSeconds: ASSUMPTIONS.pollSeconds,
    joinBurstSeconds: ASSUMPTIONS.joinBurstSeconds,
    botShare: ASSUMPTIONS.botShare,
    core: { maxOrdersPerSecond: core, requestsPerOrder: r.checkout.coreRequestsPerOrder },
    gateway: { maxRequestsPerSecond: gw, redisOpsPerRequest: perReq },
    redis: { opsPerCpuSecond: perCpu },
    database: { ordersPerCpuSecond: db, maxCpus: ASSUMPTIONS.databaseMaxCpus },
  };
}

export function maths(r: Results = results) {
  const input = mathsInput(r);
  if (!input) return null;
  const m = scaleMaths(input);
  // Nodes for the peak: every pod planned at its headroom share of its 1-CPU limit.
  const podCpus = (m.corePods + m.gatewayPods) * ASSUMPTIONS.headroom;
  const nodes = Math.ceil(podCpus / ASSUMPTIONS.node.allocatableCpus) + 1; // + 1 for Redis, workers and the system
  return { input, ...m, nodes, nodesCostPerMonth: nodes * ASSUMPTIONS.node.pricePerMonth };
}
