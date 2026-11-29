# Tasks

## 1. Data model and contract

- [x] 1.1 Add the sales migrations:
  - 00009 (orders' shop, attribution and discount columns; promoters, codes, links, payout marks, stats links, order consents, the roll-up's order and hourly tables, audience export log, webhook endpoints, deliveries and demo-receiver receipts; the index functions);
  - 00010 (concurrent indexes, foreign keys validated).

  Add the control migration 00013 (events.shops, organisers.marketplace_listed, checkout_questions.purpose, payment accounts and their history, `control.marketplace_events()` and `eps_market_read`). Each new table has `organiser_id` and RLS. Verify with `services/internal/growth/codes_test.go` (TestGrowthTablesAreKeptPerOrganiser: organiser B reads zero rows from every new table) and the tenancy schema tests.
- [x] 1.2 Existing orders have no shop (the main shop); the roll-up's cold-start backfill counts them. Verify with TestBackfillAndRebuild in `services/internal/growth/rollup_test.go`.
- [x] 1.3 Extend `api/openapi.yaml` and regenerate the TS types and Go stubs; verify with `scripts/check-contract-drift.sh` and `services/internal/api/contract_test.go`. The extensions:
  - the sales summary, payouts, promoters, codes, links, stats links, audience and webhooks operations;
  - the code check;
  - `shop`, `promoCode` and `ref` on holds; `channel` and `discountMinor` on orders;
  - the simulator's `refs` and `refShare`;
  - the step 10 fields on `order.*` events.

## 2. Sales channels (B11)

- [x] 2.1 Build the Studio Shops screen: add a shop with its address, product subset and optional access code. Shops compile into `rules.shops` of the sale snapshot (visible products only). Verify with `services/internal/growth/channels_test.go` (shared pools, access-only refusal, products of the shop only) and `apps/web/tests/unit/snapshot-compile.test.ts`.
- [x] 2.2 Add the storefront route `/s/<brand>/<locale>/e/<event>/<shop>`, showing only that shop's products and the code gate, and record `channel` on holds and orders. Verify with `apps/web/tests/e2e/sales-channels.spec.ts`.

## 3. Codes and attribution (C6 core path)

- [x] 3.1 Add promo, influencer and access codes in the sales schema, checked at hold time, with the usage limit under the code's row lock (deviation from D1's code set: see design D1). Verify with `services/internal/growth/codes_test.go`: unlock, used up, expired, 50 concurrent uses of a 10-use code, racing the last unit, discount never below the fee.
- [x] 3.2 Tracked links: the storefront reads `?ref=` into a 7-day last-click cookie and sends it with the hold; the core resolves code-over-link attribution onto the hold and the order and puts it on `order.paid`. Verify with `services/internal/growth/attribution_test.go` and `apps/web/tests/unit/promo-links.test.ts`.
- [x] 3.3 The cart shows the discounted all-in price as soon as a code is applied. Code guessing is limited per address and session (bot scoring left for later: see design D2). Verify with `apps/web/tests/e2e/promoter-hub.spec.ts` and `services/internal/growth/guard_test.go`.
- [x] 3.4 Add the simulator knobs `refs`/`refShare`: a share of virtual fans arrives through given tracked links. Verify with `services/internal/simulation/refs_internal_test.go`.

## 4. Roll-ups and the sales dashboard (G1)

- [x] 4.1 Add the worker's `growth-rollups` consumer group: each order's contribution is recomputed under a row lock (idempotent under redelivery and XAUTOCLAIM), into hourly buckets by event, product, shop, promoter and kind. Add the 48-hour drift backstop, the cold-start backfill and `Rebuild`. Verify with `services/internal/growth/rollup_test.go` and `promoter_test.go` (redelivery counted once, expired orders ignored, refund reverses).
- [x] 4.2 Add the core sales summary endpoint. Its rules:
  - paid only, with other states as counts;
  - fees as recorded on the orders, minor units per currency, Europe/Bucharest days;
  - the simulated filter;
  - sale, upgrade and resale lines;
  - organiser scope.

  Verify with `services/internal/growth/rollup_test.go`, including the reconciliation against a direct sum of orders.
- [x] 4.3 Build the Studio Sales screen: per-product, per-day and per-shop tables; the Simulated filter and label; the sample label; live updates by polling every 2 s (deviation from SSE: see design D4). Verify with `apps/web/tests/e2e/sales-dashboard.spec.ts` (a sale paid while open appears without reload).

## 5. Promoter Hub screens (C6)

- [x] 5.1 Build the Promoters screen: create promoters with commission, codes and copyable links, and the live leaderboard. Verify with `apps/web/tests/e2e/promoter-hub.spec.ts`.
- [x] 5.2 Add the payouts list (commission × attributed net, mark paid as a record) and the revocable read-only promoter stats link. Verify with `services/internal/growth/promoter_test.go` and `apps/web/tests/e2e/promoter-hub.spec.ts`.

## 6. Audience (G3)

- [x] 6.1 Build the Audience screen over paid orders with consent flags, per organiser. Consents are recorded with their wording and time, and the questions editor marks marketing consent. The CSV export:
  - consent-only by default, in audited parts of 2,000;
  - owner-only all-buyers export;
  - formula-prefix escaping;
  - erased people excluded.

  Verify with `apps/web/tests/unit/audience-export.test.ts`, `services/internal/growth/audience_test.go` and `apps/web/tests/e2e/audience.spec.ts`.

## 7. Webhooks (G5)

- [x] 7.1 Build the Webhooks screen: add an endpoint (HTTPS only, the secret shown once and stored encrypted with `WEBHOOK_SECRET_KEY`), choose event types, rotate the secret. Verify with `apps/web/tests/e2e/webhooks.spec.ts`.
- [x] 7.2 Add the worker's `webhooks` consumer group and sender:
  - an SSRF check before each send, after DNS, connecting to the checked IP, no redirects;
  - a signed POST with a 5 s timeout;
  - 6 attempts with backoff and jitter, then the failed state;
  - auto-disable after 20 consecutive failures.

  Verify with `services/internal/webhooks/target_test.go` and `deliver_test.go`.
- [x] 7.3 Add the delivery log with Redeliver and Send test event, plus the sample-only demo receiver at `POST /v1/public/webhook-sink/{organiserId}` on the core. Verify with `apps/web/tests/e2e/webhooks.spec.ts` (a test event delivered with a verified signature).

## 8. Marketplace (A4) and payouts (A5)

- [x] 8.1 Build the `/marketplace` page (RO and EN) over published, listed events, cached until the next publish, with the sample label and the listing switch on the Studio overview. Verify with `apps/web/tests/e2e/marketplace.spec.ts`.
- [x] 8.2 Build the payment account screen (simulated connect or EPS as merchant, owner-only changes, the no-real-payments notice, switch history) and the weekly simulated payouts list. Verify with `apps/web/tests/e2e/payouts.spec.ts`.
- [x] 8.3 Add all new Studio and fan text to the RO and EN message files and the shop labels, with diacritics and ICU plurals. Verify with `apps/web/tests/unit/i18n.test.ts`.

## 9. Delivery loop (CLAUDE.md)

- [x] 9.1 Run the step's Go, Vitest and Playwright tests locally, then the full suite once; verify all green.
- [x] 9.2 Open the PR `step-10-organiser-growth` to `main`; verify CI is green and the Vercel preview and DOKS preview images are deployed.
- [x] 9.3 Run the three adversarial reviewers in parallel:
  - correctness: attribution races, redelivery, code limits;
  - security and data: RLS on every new table, webhook SSRF and secrets, CSV export consent and injection, code brute force;
  - spec and scale: every scenario tested, roll-up and polling behaviour under 100k-fan load.

  Verify that each returns a ranked findings list.
- [x] 9.4 Fix every confirmed finding or record the rejection reason in the PR, then re-run the affected tests; verify green. (Review findings 1 to 27 of PR #12: fixed or recorded in `design.md`, each mapped to its commit in the PR body.)
- [x] 9.5 Run Playwright against the deployed preview URL: desktop and phone, RO and EN on the marketplace and storefront shops, no console errors, no horizontal scroll. Add API checks against the deployed core (sales summary, code check). Verify all pass.
- [x] 9.6 Squash-merge once CI, the reviews and the deployed tests are green; verify the production deploy with the Playwright smoke test (the Sales screen, the leaderboard and the marketplace load).

## Workflow follow-up

- Archive with `/opsx:archive step-10-organiser-growth`: merge the deltas into `openspec/specs/`, add `## Status` to the proposal, tick step 10 in `docs/planning/build-plan.md`.
