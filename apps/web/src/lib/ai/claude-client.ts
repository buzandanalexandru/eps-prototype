// The real Claude API client (step 11, design D1). Server only: the key is read from
// ANTHROPIC_API_KEY on the server and never reaches the browser (importing this module from a client
// component fails the build). Deliberately the simplest request these models certainly accept: the
// plain Messages API (no beta), one non-streaming call per turn, tools with small schemas (not strict: the copilot's
// compiled grammar is too large for strict mode; our zod checks and repair rounds validate every input),
// tool_choice auto (forced tool choice is refused on these models), effort per feature (thinking
// stays the model's adaptive default), a cached system prompt, max_tokens, a timeout and one SDK
// retry. Typed SDK errors become ModelUnavailableError with the status and class for the metric.
import "server-only";
import Anthropic from "@anthropic-ai/sdk";
import { modelFor, REQUEST, type AiFeature } from "./config";
import { ModelUnavailableError, type ClientKind, type ContentParam, type ModelClient, type ModelRequest, type ModelTurn } from "./model-client";

function unavailable(err: unknown): ModelUnavailableError {
  const short = (e: Error) => e.message.replace(/\s+/g, " ").slice(0, 160);
  if (err instanceof Anthropic.APIUserAbortError) return new ModelUnavailableError("aborted", { type: err.constructor.name });
  if (err instanceof Anthropic.APIConnectionTimeoutError) return new ModelUnavailableError("timeout", { type: err.constructor.name });
  if (err instanceof Anthropic.RateLimitError) return new ModelUnavailableError("rate_limited", { status: err.status, type: err.constructor.name, message: short(err) });
  if (err instanceof Anthropic.APIError) return new ModelUnavailableError("unavailable", { status: err.status, type: err.constructor.name, message: short(err) });
  return new ModelUnavailableError("invalid_response", { type: err instanceof Error ? err.constructor.name : typeof err, message: err instanceof Error ? short(err) : "" });
}

export class ClaudeModelClient implements ModelClient {
  readonly kind: ClientKind = "claude";
  private readonly client: Anthropic;

  constructor(apiKey: string) {
    // Tests and CI never reach the API (spec: tests never call the real model).
    if (process.env.VITEST || process.env.EPS_AI_FAKE === "on") throw new Error("the real Claude client is never built in tests");
    this.client = new Anthropic({ apiKey, maxRetries: 1 });
  }

  async run(req: ModelRequest): Promise<ModelTurn> {
    const cfg = REQUEST[req.feature];
    const model = modelFor(req.feature);
    let msg: Anthropic.Message;
    try {
      msg = await this.client.messages.create(
        {
          model,
          max_tokens: cfg.maxTokens,
          output_config: { effort: cfg.effort },
          system: [{ type: "text", text: req.system, cache_control: { type: "ephemeral" } }],
          tools: req.tools.map((t) => ({ name: t.name, description: t.description, input_schema: t.input_schema as Anthropic.Tool.InputSchema })),
          tool_choice: { type: "auto" },
          messages: req.messages,
        },
        { timeout: req.timeoutMs ?? cfg.timeoutMs, signal: req.signal },
      );
    } catch (err) {
      throw unavailable(err);
    }
    const calls = msg.content.filter((b): b is Anthropic.ToolUseBlock => b.type === "tool_use").map((b) => ({ id: b.id, name: b.name, input: b.input }));
    return {
      content: msg.content as unknown as ContentParam[],
      toolCalls: calls,
      stopReason: msg.stop_reason ?? "end_turn",
      usage: {
        inputTokens: msg.usage.input_tokens ?? 0,
        outputTokens: msg.usage.output_tokens ?? 0,
        cacheReadTokens: msg.usage.cache_read_input_tokens ?? 0,
        cacheWriteTokens: msg.usage.cache_creation_input_tokens ?? 0,
      },
      model: msg.model ?? model,
    };
  }

  /** The health check: one tiny call, no tools, to see that the key, model and API answer. */
  async probe(feature: AiFeature): Promise<{ model: string; stopReason: string; usage: { inputTokens: number; outputTokens: number } }> {
    try {
      const msg = await this.client.messages.create(
        { model: modelFor(feature), max_tokens: 16, output_config: { effort: "low" }, messages: [{ role: "user", content: "Reply with the word ok." }] },
        { timeout: 20_000, maxRetries: 0 },
      );
      return { model: msg.model, stopReason: msg.stop_reason ?? "", usage: { inputTokens: msg.usage.input_tokens ?? 0, outputTokens: msg.usage.output_tokens ?? 0 } };
    } catch (err) {
      throw unavailable(err);
    }
  }
}
