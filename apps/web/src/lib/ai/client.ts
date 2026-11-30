// Which model client a request uses (step 11): the Claude API when the server has ANTHROPIC_API_KEY
// (production), else the labelled demo model. Server only; one client per request.
import "server-only";
import { ClaudeModelClient } from "./claude-client";
import { DemoModelClient } from "./demo-model";
import type { ModelClient } from "./model-client";
import type { Env } from "../env";

export function aiConfigured(env: Env = process.env): boolean {
  return !!env.ANTHROPIC_API_KEY && env.EPS_AI_FAKE !== "on";
}

export function newModelClient(env: Env = process.env): ModelClient {
  return aiConfigured(env) ? new ClaudeModelClient(env.ANTHROPIC_API_KEY!) : new DemoModelClient();
}
