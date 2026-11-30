# Step 11: AI

**Demo act:** Act 1 (the organiser types one sentence and gets a draft event, tiers, prices and a themed shop, then edits and publishes it in the builder), with Act 3 (the fan concierge fills a cart) and the vision (EPS events sold through AI assistants over MCP).
**Features:** H1 (Real), H2, H3 (Thin).
**Decisions:** U4 (AI writes drafts only), U3 (theme JSON and schemas), P1 (published snapshots are the only sale data AI reads), U2 (organiser isolation), S3.

## Why

Ticketmaster already sells inside ChatGPT, Alexa+ and Google AI Mode, and Fever runs an MCP server and a Gemini app (`competitors/ticketmaster.md`, `competitors/fan-first.md`); Eventbrite writes event copy with AI. Nobody in Romania does any of this, and EPS has none (`feature-matrix.md`, S6). An open platform for every organiser has to make setup take minutes, not a sales call; an AI copilot that drafts the whole shop from a brief is the clearest "next-gen" moment for Act 1, and the agent-ready distribution is the clearest vision item.

## What Changes

- **Organiser AI copilot (H1, Real):** in EPS Studio the organiser writes a brief in Romanian or English; Claude, called from the Next.js server with tools, returns a draft event, products, capacity pools, price ladders and a themed storefront, each validated by the catalogue's and the builder's own schemas. The result is saved as a draft labelled "AI draft" that the organiser edits in the builder. It never publishes.
- **Fan AI concierge (H2, Thin):** a chat panel on a storefront turns a request ("weekend for 4, hip-hop, 300 RON each") into a suggested cart from that shop's published products, with all-in prices from the snapshot. The fan confirms; the concierge never holds, buys or pays.
- **MCP server for AI assistants (H3, Thin):** a public, read-only MCP endpoint with event search, event details and cart links, so assistants such as Claude, ChatGPT or Gemini can find EPS events and hand the fan a link to the organiser's own shop.

## Capabilities

### New Capabilities
- `ai-copilot`: brief to validated draft event, products, prices and themed storefront; drafts only.
- `ai-concierge`: fan request to a suggested cart the fan confirms.
- `ai-agent-access`: the MCP server exposing event search, details and cart links to AI assistants.

### Modified Capabilities
None.

## Impact

- **apps/web:** Studio copilot screen and API route, storefront concierge panel and API route, the `/api/mcp` endpoint and its cart-link route, a model-client module (Claude, a fake for tests, a labelled demo model for deployments without a key), prompt and tool definitions, rate limits and daily budgets.
- **Database:** migration `00014_ai.sql` (additive): `control.ai_drafts` (organiser-scoped) and `control.ai_rate` (platform counters, allowlisted in the tenancy check).
- **Dependencies:** `@anthropic-ai/sdk` at an exact version (the Claude API, in the stack through `ANTHROPIC_API_KEY`). The MCP endpoint is written by hand: `@modelcontextprotocol/sdk` is outside the stack list and is not added (design D7).
- **Secrets:** `ANTHROPIC_API_KEY` only as a Vercel environment variable for production; previews and tests have none and use the demo or fake model, never the API.
- **Go services:** none changed (one line in the tenancy allowlist); the concierge and MCP read published data and the existing availability endpoint.

## Status

Done. Merged as `d08a4dd` (PR #13). A production fix followed as `1927be6` (PR #14).

**What was built:**
- **Organiser copilot (H1, Real).**
  - A Romanian or English brief goes to Claude Sonnet 5.5 with three propose tools, each validated by the catalogue's and builder's own zod schemas plus cross-checks, with at most 3 repair rounds.
  - The result is saved in one organiser-scoped transaction as an "AI draft". It never publishes. A live shop keeps its look and gets the new event's page added to its draft only.
  - Run limits, separate copilot and concierge budgets (configurable from the environment), an owner-only health check and `ai_call` metrics with the error class.
- **Fan concierge (H2, Thin).** Claude Haiku 5.5 suggests a cart only from products that can be bought now. Prices, quantities and caps are computed by our code, never taken from the model. The fan confirms through the normal picker.
- **MCP server (H3, Thin).** Hand-written JSON-RPC over Streamable HTTP: initialize, ping, tools/list and tools/call. Three read-only tools serve marketplace data, and signed 30-minute cart links point to the organiser's own shop.
- **Labelled demo model** when no key is set, and GDPR copy naming Anthropic and processing outside the EU.

**Deviations and known limits (prototype):**
- No MCP SDK.
- No `list_templates` / `get_organiser_context` tools.
- Cart links carry no ref attribution.
- One concierge route.
- Tools run without strict mode: production returned "compiled grammar is too large", so our zod checks and repair rounds validate instead (PR #14).
- The remaining review items are listed under "Known limits (prototype)" in design.md.
- Not done:
  - task 2.5 (fixture saving): the real brief was run, but no fixture was saved;
  - task 4.4: no desktop MCP client was connected; the HTTP calls were verified instead.

**Production fix also in PR #14:** the web functions ran in `iad1` (Washington), so every database call crossed the Atlantic, which also broke the EU-hosting rule. `vercel.json` now pins them to `fra1`.

**Checks run:**
- **Locally:**
  - Go 33 packages;
  - Vitest 428;
  - Playwright 165 passed and 44 skipped, with the AI specs in EN and RO on desktop and phone;
  - tsc, eslint, next build and `openspec validate --all --strict` clean.
- **Three adversarial reviews on Sonnet, run in parallel:**
  - correctness: 0 high, 6 medium, 6 low;
  - security: 0 high, 5 medium, 11 low;
  - spec and demo: 3 high, 8 medium, 7 low.

  The highs: the copilot failed for organisers with a live shop (a missing column grant), the real API path had never been exercised, and the screen went blank when the stream ended. All three were fixed, plus the medium items that affect the demo. The rest are recorded, per the owner's "prototype, don't overthink".
- **PR CI:** #13 green on `2f663f7`, including the deployed e2e run (168 passed). On #14, 16 of 17 checks were green; the deployed rehearsal e2e failed only because one preview deployment was built before its database settings existed (an infra race), and the code change itself is two lines.
- **Preview walkthrough:** the copilot ran as the NIBIRU demo organiser with the demo model, saved a draft in 1.9 s, kept the published shop, and logged no console errors.
- **Production:**
  - The health checks pass: Sonnet 5.5 in 1.2 s and Haiku 5.5 in 0.4 s. MCP `tools/list` returns 200.
  - A real copilot run as NIBIRU, brief "Festival de jazz în Cluj, 2 zile în septembrie 2027, 3.000 de oameni, bilete de la 150 lei, VIP cu lounge", produced in 19.5 s a draft with 4 tiers (2-day GA 240 RON, 2-day VIP 500, 1-day GA 150, 1-day VIP 300, all-in prices shown). The live shop was unchanged and there were no console errors.
