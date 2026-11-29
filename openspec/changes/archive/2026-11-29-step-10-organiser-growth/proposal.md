# Step 10: Organiser growth

**Demo act:** Act 2 (the sales dashboard and the promoter leaderboard filling live from simulator sales, the second VIP shop on the same event), with Act 1 touches (payment account connect) and Vision-act breadth (marketplace, audience export, webhooks).
**Features:** G1 (Real), C6, G3, G5, B11, A4, A5 (Thin).
**Decisions:** P1, P2, P3, O3, U2, R2, S3 (see `docs/planning/architecture.md`).

## Why

After step 9 the platform sells well but gives the organiser almost nothing back: no view of revenue, no growth tools, no way to own or move their data. Tixr (Rewards, Promoter System, owned data, webhooks), Shotgun (CRM, ambassador cashback) and Eventbrite (real-time dashboards, tracking links, REST + webhooks) show that this is what organisers choose a platform for, and EPS today has none of it (`docs/research/feature-matrix.md`, S7). EPS also already sells NIBIRU through eMAG, so "one event, several shops" is a real need (`nibiru-eps-teardown.md` §7).

## What Changes

- **Sales dashboard (G1, Real):** orders, gross revenue, fees and net per product and per day for each event and brand, live while the on-sale runs, with simulated and sample sales labelled.
- **Influencer & Promoter Hub (C6, Thin):** promoters and influencers with their own discount codes and tracked links; ordinary promo codes and access codes for presales and partners; sales attributed per code and link through checkout and the event stream; a live leaderboard and a payouts list (commission owed, simulated).
- **Audience (G3, Thin):** a buyers table per organiser with consent flags and a CSV export that only includes consenting, non-deleted buyers.
- **Webhooks (G5, Thin):** organiser webhook endpoints subscribed to `order.paid`, `ticket.issued` and other stream events, signed deliveries with retries, a delivery log and a test button.
- **Sales channels (B11, Thin):** several shops on one event (presale, VIP, partner such as a marketplace channel) at `/s/<brand>/<locale>/e/<event>/<shop>`, each with its own products and optional access code, all drawing on the same capacity pools.
- **Marketplace (A4, Thin):** one public page listing every organiser's published events that opted in, linking to their own shops.
- **Payouts (A5, Thin):** a payment account screen per organiser (connect your own merchant account or let the platform act as merchant, both simulated) and a simulated payouts list.

## Capabilities

### New Capabilities
- `organiser-dashboard`: live sales figures per event, brand, product and day, with fees and net.
- `promoter-hub`: promoters, influencer and promo/access codes, tracked links, attribution, leaderboard, promoter payouts list.
- `audience`: the organiser-owned buyer list, consent flags and export.
- `webhooks`: organiser endpoints, signed event delivery, retries and the delivery log.
- `sales-channels`: several shops per event with their own products and rules over shared pools.
- `marketplace`: the cross-organiser public listing of published events.
- `payouts`: the organiser's payment account choice and the simulated payout list.

### Modified Capabilities
None. Cross-step behaviour (attribution carried on orders, channel recorded on orders, codes at checkout) is written in this step's own capabilities, per `spec-map.md`.

## Impact

- **apps/web:** EPS Studio screens (Sales, Promoters, Shops, Audience, Webhooks, Payouts), the public `/marketplace` and `/promoter/<token>` pages, the storefront's `/s/<brand>/<locale>/e/<event>/<shop>` pages, `?ref=` links and code entry, the marketing purpose of checkout consents.
- **services/core:** channel, attribution and discount on holds and orders, code validation at hold time, the sales summary, promoters, audience and webhook endpoints, the demo webhook receiver.
- **services/worker:** stream consumers for the sales and promoter roll-ups and for webhook delivery.
- **api/openapi.yaml:** sales summary, code check, promoters, audience, webhooks and payouts operations; shop, code and ref on holds; channel and discount on orders.
- **Postgres:** control (event shops, marketplace listing, consent purpose, payment accounts, the marketplace function) and sales (promoters, codes, links, order attribution, consents, roll-ups, audience exports, webhook endpoints and deliveries), all with organiser ID and row-level security.
- **Secrets:** `WEBHOOK_SECRET_KEY` (eps-runtime; core and worker).
- No new dependencies.

## Status

Done. Merged as `f2d7a1b` (PR #12, squash). The corrected design wording for review item 20 lands with this archive commit.

**What was built:**
- **Sales dashboard (G1, Real).**
  - Gross, fees and net per event, brand, shop, product and day, in Bucharest time. Sales, resale and upgrades are shown as separate lines, refunds and cancelled plans are removed, and simulated sales appear only under a labelled filter.
  - The roll-up worker applies orders in batches of 100 under a lock per organiser, with the hot rows written last. It recomputes each order's contribution from the order itself, so redelivery or reclaim never double-counts.
  - The cold-start backfill and a drift backstop keyed on `updated_at` skip any order that fails. An order whose snapshot is missing is counted and logged, and an event that keeps failing goes to a dead-letter stream after 5 deliveries.
  - New metrics: lag, drift found, dead letters and missing snapshots.
- **Promoter hub (C6).**
  - Promoters, influencer and promo codes, access codes and tracked links.
  - Codes are checked at hold time. A use limit is enforced through a counter kept by a trigger, under a row lock taken only for limited codes (2 s wait, then a retryable 503).
  - The discount is capped so the price never falls below the platform fee, and the shop, the cart, the instalment preview and the charge all show the same all-in price.
  - Attribution is decided once per order: a code wins, otherwise the last link clicked within 7 days.
  - Commission is earned on paid, non-refunded net. A refund after payout shows as "to recover".
  - A late payment over a code's limit is refunded.
  - The guessing guard counts first: 10 per session, 50 per address (IPv6 by /64), 5,000 per event, with one uniform "not valid" answer.
  - The live leaderboard (2 s poll), payouts marked as a record only, and revocable stats links.
  - Simulator refs: Studio's simulator panel sends a share of virtual fans through chosen tracked links.
- **Audience (G3).**
  - Consents are recorded with their wording and time. Marketing consent can never be required, and fans can withdraw it from their account.
  - "Every buyer" is owner-only.
  - Lists and exports are audited with the server cursor, paged with a keyset, and exported as CSV with every cell quoted and formula starts after `,` and `;` neutralised.
  - Erased people are excluded.
- **Webhooks (G5).**
  - Signing: per-endpoint AES-GCM secrets with a key id and associated data, shown once, and a 24 h rotation overlap. HMAC `v1=` signatures over `ts.body`, with a stable event id.
  - Sending:
    - A continuous pool of 16 senders, fair per endpoint and per organiser.
    - Six attempts with backoff, and automatic disable after 20 failures in a row, with the disabled endpoint's deliveries parked.
    - No delivery is created when no active endpoint wants the event.
  - SSRF guard:
    - Addresses are checked after DNS and the connection goes to the checked IP; redirects are never followed.
    - Only ports 443 and 8443, only global-unicast IPv6, and the platform's own ingress is refused.
  - Rehearsal events are decided from the order row and never sent.
  - Demo receiver: verified receipts only, rate-limited per IP.
- **Sales channels (B11).**
  - Several shops per event, sharing the event's pools.
  - Access-only shops list no public products. They sell only the hidden products their codes unlock, and show no price before a code.
  - The shop is recorded on the order.
- **Marketplace (A4):** opt-in (only the sample organisers are listed), paged 30 per page, public snapshot fields only.
- **Payouts (A5):** a simulated "connect" flow that collects nothing, and weekly simulated payouts. Paid weeks are frozen, and later refunds appear as adjustments.

**Deviations:**
- Codes live in the sales schema, checked inside the hold's transaction, rather than in a Redis set.
- The dashboard polls every 2 s instead of streaming.
- No `snapshot.published` webhook; `order.refunded` and `order.cancelled` are offered instead.
- Minimum code length is 5.
- Wrong codes are rate-limited but not fed into the bot score.
- The rehearsal guard counts only live signs of a run.
- A redelivery after a stream trim reuses the stored delivery body.

**Checks run:**
- **Locally:**
  - Go: 33 packages, 473 test functions, including the ported reproductions (webhook starvation, roll-up poison, late code payment).
  - Vitest: 380.
  - Playwright on the full stack: 158 passed, 44 skipped.
  - tsc, eslint, next build, helm lint and template, actionlint, contract drift, `openspec validate --all --strict` and the Vercel ignore tests are clean.
- **Three adversarial reviews in parallel:**
  - correctness: 3 high, 4 medium, 9 low;
  - security and fraud: 0 high, 5 medium, 11 low;
  - spec, scale and demo: 4 high, 7 medium, 5 low.

  The highs were:
  - webhook starvation across organisers;
  - one order halting the roll-up backfill;
  - rehearsal orders reaching real webhooks;
  - no simulator refs UI for Act 2;
  - roll-up throughput;
  - the code row lock starving the database pool;
  - webhook throughput.

  These were consolidated into 27 items, all fixed or recorded. The PR body maps each item to its commit.
- **PR CI:** all 17 checks pass on `85ad879`. The deployed e2e run passed 158 and skipped 44.
- **My Playwright walkthrough on the preview:**
  - A promoter with a 10% code and a link.
  - A fan on a phone in RO, arriving through the link, applied the code. The card, the instalment preview, the cart, the checkout total and the provider all showed 497,24 RON (552,48 RON before the discount).
  - The leaderboard moved 1.5 s after payment.
  - A link-only sale: the 7-day `eps_ref` cookie was set and the sale was counted after 0.5 s.
  - The marketplace on desktop and phone, in RO and EN, listed only the labelled sample events.
  - No console errors and no horizontal scroll.
- **Production:**
  - Deploy run green, including `WEBHOOK_SECRET_KEY` in the runtime secret and migrations sales 00009 and 00010 and control 00013.
  - Production Playwright smoke:
    - Promoter "Ana Ionescu" was created with code ANA10 and a tracked link.
    - A fan on a phone in RO paid 497,24 RON with the code, the same as shown, and the leaderboard showed 1 ticket at once.
    - A link-only sale took her to 2 tickets within about 1 s.
    - The marketplace listed NIBIRU Resort and NIBIRU Festivals (labelled as sample data) and nothing else.
    - No console errors and no horizontal scroll.
  - Left for step 13 demo preparation (Studio only, no code): the hidden VIP product and the access-only `vip` shop on Galaxia 2027, a marketing consent question, a republish, and then creating the rehearsal with the promoters' tracked links.
