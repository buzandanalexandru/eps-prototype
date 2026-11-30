# Tasks

## 1. Model client and settings

- [x] 1.1 Re-check the current Claude model IDs and request rules in the claude-api reference and record the chosen models in one config module (`lib/ai/config.ts`: Sonnet 5.5 for the copilot, Haiku 5.5 for the concierge, overridable per deployment); verify `ai-model-client.test.ts` asserts the config
- [x] 1.2 Add `@anthropic-ai/sdk` at an exact version; write `ClaudeModelClient` (the simplest certainly valid request after review: plain non-streaming Messages API, per-feature effort, `tool_choice: auto`, small strict tool schemas, typed errors logged with their class, per-turn timeouts within a 200 s deadline, cached system prompt) and the owner-only health check reading `ANTHROPIC_API_KEY` on the server only; verify a type check and that the module imports `server-only` (next build refuses it in client components)
- [x] 1.3 Write `FakeModelClient`, the fixtures (valid draft, Romanian brief, invalid-then-repaired, low contrast, out-of-range values; refusal, timeout, unknown tool and truncation scripted) and the labelled `DemoModelClient` for deployments without a key; verify `apps/web/tests/unit/ai-model-client.test.ts` passes with no key set and that the real client cannot be built in tests
- [ ] 1.4 Confirm `ANTHROPIC_API_KEY` exists in the Vercel project for production without reading its value; left to the orchestrator (the step brief says it is set for production only, and this session does not use the Vercel tools)

## 2. Organiser copilot (H1)

- [x] 2.1 Proposal schemas for `propose_event`, `propose_products`, `propose_storefront` as strict tool schemas (the builder's `strictSchemaOf`), mapped onto the catalogue's and builder's own inputs; the organiser context as a data block instead of read tools (design D3); verify `ai-copilot.test.ts`
- [x] 2.2 Copilot loop: validate each proposal (schemas, cross-checks, contrast, diacritics), return `is_error` results for repair, stop after 3 repair rounds, save all parts in one transaction (readiness check included) as drafts marked `source=ai` with an `ai_drafts` row; verify the repair, give-up, contrast, fee-policy, publish-request and injection scenarios in `apps/web/tests/unit/ai-copilot.test.ts`
- [x] 2.3 Limits and failures: brief length cap, 10 runs per organiser and per user per hour, daily cost budgets per feature failing closed, refusal and outage messages, metrics without brief text (migration `00014_ai.sql`); verify the limit, budget and unavailable scenarios in `apps/web/tests/unit/ai-copilot.test.ts`
- [x] 2.4 Studio copilot screen with progress (event, tickets, shop), an elapsed counter, an error when the answer never ends, the model label, the AI draft banner (copilot, event page, builder) and "Open in builder"; publish stays the builder's human action; verify `apps/web/tests/e2e/ai-copilot.spec.ts` with the demo model (desktop and phone, EN and RO)
- [ ] 2.5 Run the rehearsed demo brief once against the real API and save the produced draft as a fixture; needs the production key (previews have none), so it is left for after merge

## 3. Fan concierge (H2)

- [x] 3.1 Concierge route with `search_products` and `suggest_cart` over the event's published products, server-side checks (existence, sale status, lottery, sold-out days, caps by the picker's rules, availability without holds, fails closed) and snapshot prices; verify `apps/web/tests/unit/ai-concierge.test.ts`
- [x] 3.2 Event-page panel (RO and EN, AI suggestion label, Add to cart into the normal picker, no stored history); verify `apps/web/tests/e2e/ai-concierge.spec.ts` with the demo model

## 4. MCP server (H3)

- [x] 4.1 Decide the MCP dependency: not added (outside the stack, owner not asked); the endpoint is hand-written JSON-RPC over Streamable HTTP; verify the decision is recorded in design D7 and the PR
- [x] 4.2 `/api/mcp` with `initialize`, `ping`, `tools/list`, `tools/call`, `search_events`, `get_event` (availability bands) and `create_cart_link` (signed 30-minute token), rate limit 60 per minute per address; verify `apps/web/tests/unit/mcp-server.test.ts`
- [x] 4.3 The cart-link route opens the organiser's shop and the picker pre-fills the cart (an expired or altered link: empty cart and a message); verify `apps/web/tests/e2e/mcp-cart-link.spec.ts`
- [ ] 4.4 Connect a real MCP client (Claude desktop or the MCP inspector) to the deployed preview and search for the sample events; left for the video preparation (needs a desktop client); the e2e test drives the same calls over HTTP

## 5. Delivery loop (CLAUDE.md)

- [x] 5.1 Run the step's Vitest and Playwright tests locally, then the full suite once; verify all green with no API key in the environment
- [ ] 5.2 Open the PR `step-11-ai` to `main`; verify CI is green and the preview is deployed
- [ ] 5.3 Run the three adversarial reviewers in parallel (left to the orchestrator)
- [ ] 5.4 Fix every confirmed finding or record the rejection in the PR, then re-run the affected tests
- [ ] 5.5 Run Playwright against the deployed preview (desktop and phone, RO and EN for the concierge panel, no console errors, no horizontal scroll) plus an MCP tools/list check against the deployed endpoint (CI's deployed-preview e2e job)
- [ ] 5.6 Squash-merge once CI, reviews and deployed tests are green; verify production with the Playwright smoke test (copilot screen loads, concierge panel opens, `/api/mcp` lists tools)

## Workflow follow-up

- Archive with `/opsx:archive step-11-ai`: merge the deltas into `openspec/specs/`, add `## Status` to the proposal, tick step 11 in `docs/planning/build-plan.md`.
