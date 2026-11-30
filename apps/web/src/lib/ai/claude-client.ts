// The real Claude API client (step 11, design D1). Server only: the key is read from
// ANTHROPIC_API_KEY on the server and never reaches the browser (importing this module from a client
// component fails the build). Streaming with finalMessage(), adaptive thinking with a per-feature
// effort, strict tools with eager input streaming (we validate every input ourselves), tool_choice
// auto (forced tool choice is not available on these models), the cached system prompt and tools,
// the server-side refusal fallback on the copilot's Sonnet, and typed SDK errors mapped to
// ModelUnavailableError after the SDK's own retries.
import "server-only";
import Anthropic from "@anthropic-ai/sdk";
import { modelFor, REQUEST } from "./config";
import { ModelUnavailableError, type ClientKind, type ContentParam, type ModelClient, type ModelRequest, type ModelTurn } from "./model-client";

export class ClaudeModelClient implements ModelClient {
  readonly kind: ClientKind = "claude";
  private readonly client: Anthropic;

  constructor(apiKey: string) {
    // Tests and CI never reach the API (spec: tests never call the real model).
    if (process.env.VITEST || process.env.EPS_AI_FAKE === "on") throw new Error("the real Claude client is never built in tests");
    this.client = new Anthropic({ apiKey, maxRetries: 2 });
  }

  async run(req: ModelRequest): Promise<ModelTurn> {
    const cfg = REQUEST[req.feature];
    const model = modelFor(req.feature);
    // The server-side refusal fallback is offered on Sonnet (copilot); Haiku has none.
    const fallback = req.feature === "copilot" ? { betas: ["server-side-fallback-2026-07-01"], fallbacks: "default" as const } : {};
    let jsonRetries = 0;
    for (;;) {
      try {
        const stream = this.client.beta.messages.stream(
          {
            model,
            max_tokens: cfg.maxTokens,
            thinking: { type: "adaptive" },
            output_config: { effort: cfg.effort },
            system: [{ type: "text", text: req.system, cache_control: { type: "ephemeral" } }],
            tools: req.tools.map((t) => ({ ...t, input_schema: t.input_schema as Anthropic.Beta.BetaTool.InputSchema, strict: true, eager_input_streaming: true })),
            tool_choice: { type: "auto" },
            messages: req.messages,
            ...fallback,
          },
          { timeout: cfg.timeoutMs },
        );
        const msg = await stream.finalMessage();
        const calls = msg.content.filter((b): b is Anthropic.Beta.BetaToolUseBlock => b.type === "tool_use").map((b) => ({ id: b.id, name: b.name, input: b.input }));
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
      } catch (err) {
        if (err instanceof Anthropic.APIConnectionTimeoutError) throw new ModelUnavailableError("timeout");
        if (err instanceof Anthropic.RateLimitError) throw new ModelUnavailableError("rate_limited");
        if (err instanceof Anthropic.APIError) throw new ModelUnavailableError("unavailable");
        // A tool input that could not be parsed at all, or a connection dropped mid-stream: re-issue once.
        if (jsonRetries++ < 1) continue;
        throw new ModelUnavailableError("invalid_response");
      }
    }
  }
}
