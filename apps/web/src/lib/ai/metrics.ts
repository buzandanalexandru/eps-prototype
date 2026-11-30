// AI metrics (step 11, design D5): one JSON line per call on stdout (Vercel's logs), with counts,
// tokens, cost, latency and the outcome. Never a brief, a fan message, a prompt or an address.
import type { AiFeature, Usage } from "./config";

export type AiMetric = {
  feature: AiFeature | "mcp";
  outcome: string;
  model?: string;
  demo?: boolean;
  turns?: number;
  repairs?: number;
  usage?: Usage;
  costMicros?: number;
  latencyMs: number;
  /** Validation failures, refusals, dropped items, tool name: counts and codes only. */
  detail?: Record<string, string | number>;
};

export function logAi(m: AiMetric): void {
  console.info(JSON.stringify({ msg: "ai_call", ...m }));
}
