// One model-client interface for every AI feature (step 11, design D2). The real client
// (claude-client.ts, server only) calls the Claude API; tests inject FakeModelClient, which replays
// scripted turns; a deployment without ANTHROPIC_API_KEY uses the demo model (demo-model.ts), which is
// labelled "Demo model: answers are canned" and never presented as Claude.
import type Anthropic from "@anthropic-ai/sdk";
import type { AiFeature, Usage } from "./config";

export type ToolDef = { name: string; description: string; input_schema: Record<string, unknown> };
export type MessageParam = Anthropic.MessageParam;
export type ContentParam = Anthropic.ContentBlockParam;

export type ModelRequest = {
  feature: AiFeature;
  /** Fixed per feature (cached): never holds organiser or fan text. */
  system: string;
  tools: ToolDef[];
  messages: MessageParam[];
  /** This call's timeout (the caller passes the smaller of the per-turn limit and the time left). */
  timeoutMs?: number;
  /** Aborts the call (the client closed the request). */
  signal?: AbortSignal;
};

export type ToolCall = { id: string; name: string; input: unknown };

export type ModelTurn = {
  /** The assistant content exactly as returned (thinking blocks included), appended unchanged to the history. */
  content: ContentParam[];
  toolCalls: ToolCall[];
  /** end_turn, tool_use, max_tokens, refusal, pause_turn, ... */
  stopReason: string;
  usage: Usage;
  /** The model that served the turn (a server-side fallback may differ from the requested one). */
  model: string;
};

export type ClientKind = "claude" | "demo" | "fake";

export interface ModelClient {
  readonly kind: ClientKind;
  run(req: ModelRequest): Promise<ModelTurn>;
}

/** The API could not answer after its retries (outage, timeout, rate limit, bad response). */
export class ModelUnavailableError extends Error {
  constructor(
    readonly reason: "timeout" | "unavailable" | "rate_limited" | "invalid_response" | "aborted",
    /** For the metric: the HTTP status, the error class and a short message (never a prompt). */
    readonly detail: { status?: number; type?: string; message?: string } = {},
  ) {
    super(`model unavailable: ${reason}`);
    this.name = "ModelUnavailableError";
  }
}

export const ZERO_USAGE: Usage = { inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0 };

/** A scripted turn: tool calls and/or text, or a thrown failure. */
export type ScriptedTurn =
  | { toolCalls?: { name: string; input: unknown }[]; text?: string; stopReason?: string; usage?: Partial<Usage> }
  | { fail: ModelUnavailableError["reason"] };

/** A turn by position, or computed from the request (to react to tool results). */
export type Script = ScriptedTurn[] | ((req: ModelRequest, turn: number) => ScriptedTurn);

export function scriptedTurn(t: ScriptedTurn, n: number, model: string): ModelTurn {
  if ("fail" in t) throw new ModelUnavailableError(t.fail);
  const calls = (t.toolCalls ?? []).map((c, i) => ({ id: `toolu_fake_${n}_${i}`, name: c.name, input: c.input }));
  const content: ContentParam[] = [
    ...(t.text ? [{ type: "text" as const, text: t.text }] : []),
    ...calls.map((c) => ({ type: "tool_use" as const, id: c.id, name: c.name, input: c.input as Record<string, unknown> })),
  ];
  return {
    content,
    toolCalls: calls,
    stopReason: t.stopReason ?? (calls.length ? "tool_use" : "end_turn"),
    usage: { ...ZERO_USAGE, inputTokens: 1000, outputTokens: 500, ...(t.usage ?? {}) },
    model,
  };
}

/** Replays a script; records every request so tests can assert what was sent. No network. */
export class FakeModelClient implements ModelClient {
  readonly kind: ClientKind = "fake";
  readonly requests: ModelRequest[] = [];
  constructor(
    private readonly script: Script,
    private readonly model = "fake-model",
  ) {}
  async run(req: ModelRequest): Promise<ModelTurn> {
    const n = this.requests.length;
    this.requests.push(structuredClone(req));
    const t = typeof this.script === "function" ? this.script(req, n) : this.script[n];
    if (!t) return scriptedTurn({ text: "", stopReason: "end_turn" }, n, this.model);
    return scriptedTurn(t, n, this.model);
  }
}

/** Every tool_result block of the last user message (for scripts that react to validation). */
export function lastToolResults(req: ModelRequest): { id: string; isError: boolean; text: string }[] {
  const last = req.messages.at(-1);
  if (!last || last.role !== "user" || typeof last.content === "string") return [];
  return last.content
    .filter((b): b is Anthropic.ToolResultBlockParam => b.type === "tool_result")
    .map((b) => ({ id: b.tool_use_id, isError: b.is_error === true, text: typeof b.content === "string" ? b.content : JSON.stringify(b.content) }));
}

/**
 * A strict tool schema kept to keywords every strict tool certainly accepts: types, properties,
 * required, additionalProperties false, items, enum, anyOf, descriptions. Patterns and formats are
 * dropped (our zod schemas enforce them after the call).
 */
export function plainToolSchema(schema: Record<string, unknown>): Record<string, unknown> {
  const walk = (n: unknown): unknown => {
    if (Array.isArray(n)) return n.map(walk);
    if (!n || typeof n !== "object") return n;
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(n as Record<string, unknown>)) {
      if (k === "pattern" || k === "format" || k === "const") continue;
      out[k] = k === "properties" ? Object.fromEntries(Object.entries(v as Record<string, unknown>).map(([p, x]) => [p, walk(x)])) : walk(v);
    }
    return out;
  };
  return walk(schema) as Record<string, unknown>;
}
