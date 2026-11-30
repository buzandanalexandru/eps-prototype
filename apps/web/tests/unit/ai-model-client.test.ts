// Spec ai-copilot "Tests never call the real model" (step 11, design D2): every AI test runs against
// the fake client; the real client cannot be built in tests; without a key the app uses the labelled
// demo model; nothing reaches the network.
import { afterEach, describe, expect, it, vi } from "vitest";
import { FakeModelClient, ModelUnavailableError } from "@/lib/ai/model-client";
import { DemoModelClient, DEMO_MODEL } from "@/lib/ai/demo-model";
import { aiConfigured, newModelClient } from "@/lib/ai/client";
import { ClaudeModelClient } from "@/lib/ai/claude-client";
import { DEFAULT_MODELS, costMicros, modelFor } from "@/lib/ai/config";
import { runCopilot } from "@/lib/ai/copilot/run";
import { COPILOT_TOOLS } from "@/lib/ai/copilot/proposal";
import { CONCIERGE_TOOLS } from "@/lib/ai/concierge";

describe("model client", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("CI without a key: AI tests pass against fixtures and no request reaches the Claude API", async () => {
    const fetchSpy = vi.fn(async () => new Response("{}"));
    vi.stubGlobal("fetch", fetchSpy);
    expect(process.env.ANTHROPIC_API_KEY ?? "").toBe("");
    expect(aiConfigured({})).toBe(false);
    expect(newModelClient({}).kind).toBe("demo");
    // The demo model drafts through the same tools and checks, end to end, with no network.
    const saved: unknown[] = [];
    const r = await runCopilot({
      client: new DemoModelClient(),
      brief: "Beach festival",
      ctx: { languages: ["ro", "en"], currency: "RON", today: "2026-12-01", organiserName: "O", brandName: "B", feePolicy: "pass_on", templates: ["festival"] },
      save: async (d) => (saved.push(d), { ok: true, eventId: "x" }),
    });
    expect(r).toMatchObject({ status: "saved", model: DEMO_MODEL });
    expect(saved).toHaveLength(1);
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("the real client is never built in tests, even with a key", () => {
    expect(() => new ClaudeModelClient("sk-ant-test")).toThrow(/never built in tests/);
    expect(() => newModelClient({ ANTHROPIC_API_KEY: "sk-ant-test" })).toThrow(/never built in tests/);
    expect(newModelClient({ ANTHROPIC_API_KEY: "sk-ant-test", EPS_AI_FAKE: "on" }).kind).toBe("demo");
  });

  it("the fake client replays its script, records requests and reports failures as unavailable", async () => {
    const fake = new FakeModelClient([{ toolCalls: [{ name: "t", input: { a: 1 } }] }, { fail: "timeout" }]);
    const t = await fake.run({ feature: "concierge", system: "s", tools: [], messages: [{ role: "user", content: "hi" }] });
    expect(t.toolCalls).toEqual([{ id: "toolu_fake_0_0", name: "t", input: { a: 1 } }]);
    expect(t.stopReason).toBe("tool_use");
    await expect(fake.run({ feature: "concierge", system: "s", tools: [], messages: [] })).rejects.toBeInstanceOf(ModelUnavailableError);
    expect(fake.requests).toHaveLength(2);
  });

  it("model ids live in config and can be changed per deployment", () => {
    expect(DEFAULT_MODELS).toEqual({ copilot: "claude-sonnet-5-5", concierge: "claude-haiku-5-5" });
    expect(modelFor("copilot", {})).toBe("claude-sonnet-5-5");
    expect(modelFor("concierge", { EPS_AI_CONCIERGE_MODEL: "claude-sonnet-5-5" })).toBe("claude-sonnet-5-5");
    expect(modelFor("copilot", { EPS_AI_COPILOT_MODEL: "not a model; rm -rf" })).toBe("claude-sonnet-5-5");
    // Cost per call in micro-dollars: 10k in + 4k out on Sonnet 5.5 = $0.02 + $0.04.
    expect(costMicros("claude-sonnet-5-5", { inputTokens: 10_000, outputTokens: 4_000, cacheReadTokens: 0, cacheWriteTokens: 0 })).toBe(60_000);
  });

  it("tool schemas stay within what strict tools certainly accept", () => {
    const check = (n: unknown): void => {
      if (Array.isArray(n)) return n.forEach(check);
      if (!n || typeof n !== "object") return;
      const o = n as Record<string, unknown>;
      for (const k of ["pattern", "format", "minimum", "maximum", "minLength", "maxLength", "minItems", "maxItems", "$schema", "oneOf", "const", "default"]) expect(o, k).not.toHaveProperty(k);
      if (o.type === "object") {
        expect(o.additionalProperties).toBe(false);
        expect([...(o.required as string[])].sort()).toEqual(Object.keys(o.properties as object).sort());
      }
      Object.values(o).forEach(check);
    };
    for (const t of [...COPILOT_TOOLS, ...CONCIERGE_TOOLS]) check(t.input_schema);
  });
});

