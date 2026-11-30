// AI settings (step 11, design D1, D5): the models, the request limits, the rate limits and the
// daily cost budgets, in one place so they can be changed without touching the features. The model
// ids come from the claude-api reference (Claude Sonnet 5.5 for the copilot, Claude Haiku 5.5 for the
// concierge); EPS_AI_COPILOT_MODEL / EPS_AI_CONCIERGE_MODEL override them per deployment.
import type { Env } from "../env";

export type AiFeature = "copilot" | "concierge";

export const DEFAULT_MODELS: Record<AiFeature, string> = {
  copilot: "claude-sonnet-5-5",
  concierge: "claude-haiku-5-5",
};

const MODEL_ID = /^claude-[a-z0-9-]{3,60}$/;

export function modelFor(feature: AiFeature, env: Env = process.env): string {
  const v = feature === "copilot" ? env.EPS_AI_COPILOT_MODEL : env.EPS_AI_CONCIERGE_MODEL;
  return v && MODEL_ID.test(v) ? v : DEFAULT_MODELS[feature];
}

/** Per-request settings: output cap, wall-clock timeout, effort, model turns per run. */
export const REQUEST = {
  copilot: { maxTokens: 16_000, timeoutMs: 90_000, effort: "medium" as const, maxTurns: 6 },
  concierge: { maxTokens: 2_000, timeoutMs: 20_000, effort: "low" as const, maxTurns: 3 },
};

/** Input limits (characters). */
export const MAX_BRIEF = 2_000;
export const MAX_FAN_MESSAGE = 500;
/** At most 3 repair rounds after the first proposal (spec: ai-copilot). */
export const MAX_REPAIRS = 3;

/** Rate limits: [count, window seconds]. */
export const LIMITS = {
  copilotPerOrganiser: [10, 3600],
  copilotPerUser: [10, 3600],
  conciergePerAddress: [20, 600],
  conciergePerOrganiser: [300, 3600],
  mcpPerAddress: [60, 60],
} as const satisfies Record<string, readonly [number, number]>;

/** Prices per million tokens in micro-dollars (claude-api reference, cached 2026-11-03). */
const PRICES: Record<string, { input: number; output: number; cacheRead: number }> = {
  "claude-sonnet-5-5": { input: 2_000_000, output: 10_000_000, cacheRead: 100_000 },
  "claude-haiku-5-5": { input: 100_000, output: 500_000, cacheRead: 10_000 },
  "claude-opus-5-5": { input: 4_000_000, output: 20_000_000, cacheRead: 200_000 },
};

export type Usage = { inputTokens: number; outputTokens: number; cacheReadTokens: number; cacheWriteTokens: number };

/** Cost of one call in micro-dollars (cache writes at 1.25× input); an unknown model is priced as Opus. */
export function costMicros(model: string, u: Usage): number {
  const p = PRICES[model] ?? PRICES["claude-opus-5-5"];
  const m = (tokens: number, perMillion: number) => (tokens * perMillion) / 1_000_000;
  return Math.ceil(m(u.inputTokens, p.input) + m(u.outputTokens, p.output) + m(u.cacheReadTokens, p.cacheRead) + m(u.cacheWriteTokens, p.input * 1.25));
}

const usd = (v: string | undefined, dflt: number) => {
  const n = Number(v);
  return Number.isFinite(n) && n >= 0 && n <= 1000 ? n : dflt;
};

/**
 * Daily budgets in micro-dollars, separate per feature so the public concierge can never use up the
 * copilot's: the whole platform and each organiser. Over budget, that feature fails closed.
 */
export function dailyBudgets(feature: AiFeature, env: Env = process.env): { platform: number; organiser: number } {
  const m = (v: number) => Math.round(v * 1_000_000);
  return feature === "copilot"
    ? { platform: m(usd(env.EPS_AI_COPILOT_DAILY_BUDGET_USD, 10)), organiser: m(usd(env.EPS_AI_COPILOT_ORG_DAILY_BUDGET_USD, 2)) }
    : { platform: m(usd(env.EPS_AI_CONCIERGE_DAILY_BUDGET_USD, 5)), organiser: m(usd(env.EPS_AI_CONCIERGE_ORG_DAILY_BUDGET_USD, 1)) };
}
