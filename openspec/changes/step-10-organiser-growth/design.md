# Design: step 10, organiser growth

## Context

See `proposal.md` for why. This step builds on what steps 0–9 built:
- the immutable sale snapshot (P1) and the static shop at `/s/<brand>/<locale>/e/<event>` (step 3);
- holds, order states and kinds (`sale`, `resale`, `upgrade`), the fee recorded on every order line (`unit_all_in`, `unit_fan_fee`, `unit_organiser_net`) and the checkout's gates: caps per person (step 5), the waiting-room pass, sales windows and the lottery access gate (step 9);
- the outbox and Redis Streams with at-least-once consumer groups, an applied-id mark and XAUTOCLAIM after 30 s (P3);
- rehearsal events with their own event ids and `rehearsal = true` orders (step 6, R3);
- the GDPR erasure that anonymises orders (step 7);
- row-level security on every table, composite foreign keys and SECURITY DEFINER functions owned by dedicated NOLOGIN NOBYPASSRLS roles (U2).

Next.js writes only the control schema and Go only the sales schema (P2). Sale settings already set the pattern of organiser data in the sales schema edited from Studio through the OpenAPI contract (S3).

## Goals / Non-Goals

**Goals:**
- One attribution path that is real end to end, so the Act 2 leaderboard moves with simulator sales: a link or a code, then the hold, the order, the stream, the roll-up and the screen.
- A dashboard whose numbers reconcile exactly with the paid orders, under redelivery.
- Thin screens that are clickable and honest about what is simulated.

**Non-Goals:**
- Real merchant onboarding, KYC, bank transfers or invoicing (no real payments).
- Email or SMS campaigns, ad pixels, a public REST API beyond webhooks (named in the vision).
- Cashback paid to fans: promoter payouts are a computed list only.

## Decisions

### D1 · Shops in the snapshot; codes, links and promoters in the sales schema
- **Shops (B11)** shape what is sold, so they are sale terms:
  - `control.events.shops` (jsonb, at most 10) is compiled into `rules.shops` of the sale snapshot at publish;
  - each shop has `{slug, name, productIds, accessCode}`;
  - only visible products are kept, because the public snapshot passes rules through and a hidden product's id is never published;
  - all shops draw on the event's pools, so there is no oversell across shops.
- **Codes, links and promoters (C6)** change during a sale, so they live in the sales schema (`sales.promoters`, `sales.promo_codes`, `sales.promo_links`). Studio edits them through the contract (`/v1/organiser/events/{id}/promoters|codes`), like sale settings. The core validates a code inside the hold's own transaction, so it never reads draft tables or a cache that can go stale.
  - *Alternative (the planned design):* a code set compiled in the control schema, published on the outbox and cached in Redis. Rejected while building: the usage limit needs a row lock in the order's transaction anyway, and a cache adds an invalidation race for nothing.
- **Access-only shops and hidden products:**
  - an access code names the shop it opens (`shop`) and/or hidden products it unlocks (`unlock_product_ids`);
  - exclusives are hidden products unlocked by a code, never ids in the public snapshot;
  - **an access-only shop lists no public products** (review #7): a visible product is sold in the main shop anyway, so listing one behind a code would be a code that guards nothing. Studio refuses it (`shop_products_rule`), the compiler keeps the access shop with an empty product list, and the shop shows no "from" price until a code unlocks its hidden products.

### D2 · Codes and attribution at hold time
- **Normalising:** a code is trimmed and upper-cased: 5 to 32 letters, digits, `-` or `_`, unique per event.
- **Read-only check before stock:** a check runs before any stock is taken, for an unknown or disabled code, a code outside its window, or one already used up. A bad code never takes stock.
- **Limit in the insert transaction (review #6):** only a code with `max_uses` is locked, `FOR UPDATE`, before the order row is inserted (locking first avoids the deadlock between the order's foreign-key share lock and the update lock), with `lock_timeout` 2 s: a fan who waits longer gets a retryable 503 `EPS-BUSY`. Its uses are a counter (`promo_codes.uses`) kept by a trigger on `sales.orders` over live and paid, non-rehearsal orders carrying it (`held`, `paying`, `payment_failed`, `paid`, `issued`), so the check is one row read, not a count. An unlimited code takes no lock at all, and plain holds never touch a code row (test: 200 concurrent holds on one limited code beside plain holds).
  - Of 50 concurrent holds on a 10-use code, exactly 10 succeed.
  - A refused hold releases its stock.
  - An order that expires or is cancelled unpaid gives its use back.
  - **A late payment over the limit (review #9):** a payment that lands after its order expired and its use was given back re-checks the code; if the code is used up by then, the payment is refunded (simulated) with `EPS-CODE-USED-UP`, like a late payment over stock.
- **Discount:**
  - a percentage of the unit's all-in price (rounded down to the ban) or a fixed amount per unit;
  - it comes off the face value and the organiser's share; the fan's fee and the platform fee stay as published;
  - it is capped at the organiser's share of the unit, so the fan's price never goes below the platform fee (never below zero), and the organiser never pays to sell;
  - add-ons get none unless the code lists them;
  - lines record `unit_discount_minor` and orders record `discount_minor`; all-in = face + fan fee still holds on every line.
- **Attribution, decided once at hold time and stored on the order:**
  - `promoter_id`, `attr_source` (`code` or `link`), `code_id` and `link_id`;
  - a promoter's code wins over a link;
  - a plain promo code (no promoter) keeps the link's promoter;
  - among links, the last one clicked in 7 days wins: the storefront keeps `?ref=` in a first-party cookie per event (`eps_ref_<event>`, 7 days, overwritten on every visit through a link) and sends it with the hold;
  - an unknown or malformed ref is ignored.
- **Paths without codes or attribution:**
  - **resale and upgrade orders:** they are built outside the hold path. Rationale: the secondary market and an upgrade are not a promoter's sale, and a discount there would break the face-value cap;
  - **squads:** the squad hand-off is hidden while a code is applied or in an extra shop;
  - **lottery purchases:** the lottery gate still needs the winner's code;
  - **simulated fans:** they may carry a ref (the simulator's `refs`/`refShare` knobs) but never a code.
- **Gates kept:** every gate still applies to a coded or shop order (caps, pass, sales windows, lottery products, hold length, rehearsal-only simulator tokens), because it is the same `create()` path.
- **Resale cap:** the face value is the price paid, so a ticket bought with a discount resells at most at its discounted price.
- **Code guessing (review #8):** every code attempt (the cart check `POST /v1/shop/codes/check`, or a hold with a code) is counted **first**, atomically (one Lua script), per browser session (10), per client address (50; IPv6 cut to its /64, so a guesser cannot rotate through a subnet, and higher than the session limit so fans behind one carrier NAT are not locked out) and per event (5,000) in a 10-minute window; over any limit the attempt is refused (429 `EPS-CODE-RATE`, `retryAfter` 600) before the code is looked up, and a refused attempt counts nowhere. Once answered, an attempt that was not a guess (a right code, or one used up or outside its dates) is taken off again. Every wrong answer reads the same, "This code is not valid for this event", so unknown, disabled, used-up and expired codes cannot be told apart. The check answers fan-facing all-in prices per price step, never the organiser's share. Refusals are counted by reason (`eps_promo_codes_refused_total{reason}`) and limit hits by `eps_promo_codes_rate_limited_total`, with a warning log naming the event.
- **Code length (review #26, recorded):** the minimum stays at 5 characters: with the guess limits above, a 5-character code has 60 million values, and organisers can always choose longer ones.
- **Codes never in URLs (review #21):** the cart hands an applied code to checkout through the tab's `sessionStorage` (`eps-code:<event>`), never `?code=`, so it stays out of history, logs and referrers.
- **Codes and rehearsals (review #20, recorded):** simulated fans never type codes (the simulator has no code knob); a person who types a code in a rehearsal's own shop (testing the rehearsal by hand) gets it checked against the source event's codes, but rehearsal orders never count toward `max_uses` (the `uses` trigger and the late-payment check read non-rehearsal orders only), so a rehearsal never uses up a real code. Rehearsal fans may arrive through a tracked link: those sales are attributed and shown on the leaderboard only with the Simulated filter, and never owe commission (payouts and commission read non-simulated rows only).

### D3 · The roll-up: idempotent by recomputation
- **Consumer:** the worker's `growth-rollups` consumer group handles `order.paid`, `order.issued`, `order.refunded` and `order.cancelled`. Each event re-applies its order.
- **Apply (batched, review #5):**
  - the consumer reads up to 100 entries at a time and applies them in one transaction under one advisory lock per organiser (`hashtextextended('eps-rollup:'||org)`), so roll-up writers of one organiser never interleave (review #24);
  - loads the batch's orders and their `sales.rollup_orders` rows in one query each;
  - recomputes each order's contribution from the order row itself and sums the differences per key;
  - writes the aggregated differences to `sales.rollup_hourly`, one upsert per key, in a fixed key order (so no deadlock), with the hot rows (product-less totals) last so their row locks are held for the shortest time.
- **Throughput:** measured locally (testcontainers Postgres, batches of 100): 5,337 paid orders a second through one consumer. Across the Amsterdam cluster and Frankfurt Neon (~15 ms a round trip) a batch costs a few round trips, so the estimate is over 1,000 a second per replica, well above the sale's payment rate. Step 12's k6 run measures it on the deployment. `eps_rollup_lag_seconds` (age of the oldest applied entry) shows a lag building up.
- **Poison entries (review #2):** an order whose snapshot is gone (a reset rehearsal) is permanent, not retried: its units all count as tickets and it is logged and counted (`eps_rollup_snapshot_missing_total`). An entry that keeps failing is retried by XAUTOCLAIM up to 5 deliveries (`XPENDING` delivery count), then moved to the dead-letter stream `<stream>:dead` and acknowledged (`eps_outbox_dead_lettered_total`); one bad entry never blocks the group. The drift check and the backfill skip an order that fails to apply (`eps_rollup_orders_skipped_total`) and go on.
- **Idempotent:** a redelivered event, a claimed retry after XAUTOCLAIM or two consumers at once all see the state they already recorded and change nothing. A refund or a defaulted plan takes the contribution out again.
- **Counted:** paid and issued orders, by the hour of `paid_at`. Rehearsal orders count under their source event with `simulated = true`.
- **Backstop and backfill (`sales.rollup_drift`, a SECURITY DEFINER index function):**
  - at the start of the worker lease, a full backfill of every paid order whose contribution is missing;
  - then every minute, the orders changed (`updated_at`, review #24) in the last 48 hours whose recorded state differs from the order's (a lost event, including a refund long after the payment); `eps_rollup_drift_found_total` counts what it repaired;
  - `Rebuild(org)` drops an organiser's roll-up and recomputes it from its orders.
- **Money per kind:**
  - **sale:** gross = the all-in amount paid (after discounts); fee = gross − the organiser's share recorded on the order (the platform fee at sale time); net = the organiser's share; tickets = units of non-add-on products.
  - **upgrade:** the same formula over the upgrade's price; no tickets.
  - **resale:** gross = what the buyer paid (secondary volume); fee = 0; net = the organiser's published resale fee from the listing; no tickets.
- **Summary (`GET /v1/organiser/events/{id}/sales-summary`):**
  - shows new-ticket sales (kind sale) with every breakdown summing to them: by product, by day (`Europe/Bucharest` dates of the UTC hours, exact because the zone's offsets are whole hours) and by shop;
  - upgrades and resale are their own lines;
  - other states are counted straight from the orders, cached 10 seconds per event (review #12), and with the event's rehearsals when simulated sales are included; the leaderboard's poll (`view=leaderboard`) skips them.
  - Simulated sales come in only with `simulated=true`, and then also as their own subtotal.
  - Amounts are integers per currency (an event has one).

### D4 · Live screens by polling the roll-up
- The Sales screen and the leaderboard ask a Studio route (`/api/studio/events/{id}/sales`) every 2 seconds while visible: at most one update a second, within 3 seconds of a payment (relay 200 ms, consumer, poll).
- *Alternative:* SSE through the gateway, as in step 6. Rejected for this step: the gateway's stream is per sale with one frame per second for the queue, while these screens are per event and change only with paid orders. One indexed read of the hourly roll-up per poll is cheap for the few organiser screens open at once.

### D5 · Webhooks: endpoints and deliveries in the sales schema
- **Endpoints:**
  - `sales.webhook_endpoints` holds an HTTPS URL, event types (`order.paid`, `order.issued`, `order.expired`, `order.refunded`, `order.cancelled`) and the signing secret;
  - the secret is generated by the core, shown once and stored encrypted (AES-256-GCM with `WEBHOOK_SECRET_KEY` from `eps-runtime`; core and worker only, fail closed outside `EPS_ENV=dev`);
  - after a rotation, the previous secret also signs for 24 hours (two `v1=` values);
  - an organiser has at most 10 endpoints, checked under an advisory lock so two concurrent adds cannot pass it (review #1);
  - the stored secret is sealed with a key id byte and the organiser and endpoint ids as associated data, so a sealed secret copied to another row does not open (review #19);
  - a second rotation during the 24-hour overlap is refused (`EPS-WEBHOOK-ROTATING`), so at most two secrets ever sign.
  - `snapshot.published` is not offered: publishing happens in the control plane, outside the sales outbox.
- **Fan-out:** the worker's `webhooks` consumer group inserts one delivery per (event id, endpoint), `ON CONFLICT DO NOTHING`, for the event's own organiser under row-level security. Delivery is at least once, and receivers deduplicate on `EPS-Webhook-Id`.
  - **Rehearsal orders are never sent (review #3):** decided from the order row (`rehearsal`), not from the payload; every order event's payload now also carries `kind` and `simulated`.
  - **No work without a subscriber (review #1):** the organisers' active event types are cached in Redis by a version key bumped on every endpoint change; an event no active endpoint takes inserts nothing.
  - **Bounded backlog:** at most 5,000 pending deliveries per endpoint (`pending_count`, kept by the sender); over it, new deliveries for that endpoint are dropped and logged.
- **Sender:**
  - **claims (review #1):** due deliveries are claimed through `sales.webhook_due`, which takes the oldest due per active endpoint (`LATERAL` on the `(endpoint_id, next_at)` due index), ranks them per organiser so no organiser takes more than its share, then limits; each claim is a 30-second lease on `next_at`, so two senders never send one delivery at once. A continuous pool of 16 senders, at most 2 per endpoint, takes the next claim as soon as one finishes (no batch barrier), so one slow receiver cannot hold up others. `eps_webhook_due_backlog` and `eps_webhook_oldest_due_seconds` (from the definer `sales.webhook_backlog()`) show it falling behind;
  - **request:** a POST of `{id, type, created_at, organiser_id, data}` with `EPS-Webhook-Id`, `EPS-Webhook-Timestamp` and `EPS-Signature: v1=<hex HMAC-SHA256(secret, timestamp + "." + body)>`;
  - **success:** any 2xx within 5 seconds;
  - **retries:** 6 attempts in all, waiting 30 s, 2 min, 10 min, 1 h and 6 h (±20% jitter); then failed. Redeliver starts a new series with the same event id;
  - **disabling:** 20 failed attempts in a row turn the endpoint off (flagged, with a warning log naming the organiser and endpoint); a disabled or paused endpoint's pending deliveries are parked (`next_at = infinity`) so they cost the claim nothing, and restored when it is turned on again;
  - **manual sends (review #1):** a test ping at most 5 a minute per endpoint, a redelivery at most once per 10 seconds per delivery and 20 a minute per endpoint; over it, 429 with a logged warning. A redelivery of an event whose stream entry was trimmed resends the stored payload, which is acceptable (review #25, recorded): the delivery row keeps the body it was first built with;
  - **bounded log:** the last 12 attempts per delivery and the last 200 deliveries per endpoint.
  - The payload carries ids and amounts of the organiser's own orders, never personal data.
- **SSRF:**
  - https only, with no credentials in the URL;
  - every address is resolved and refused if any IP is loopback, private, link-local (including 169.254.169.254), carrier-grade NAT, multicast, unspecified or reserved; for IPv6 only global unicast (`2000::/3`) is allowed, without the IPv4-compatible, site-local, Teredo, ORCHID and benchmarking ranges (review #16);
  - only ports 443 and 8443 (review #17); the platform's own ingress addresses (`EPS_INGRESS_IPS`) are refused, except for the demo receiver's path;
  - a failure is stored and shown as a generic class (`timeout`, `connect`, `tls`, `http_<status>`, `refused_target`), never the receiver's text;
  - checked at save and again before every attempt, with the connection made to the checked IP;
  - no proxy, no redirects (a 3xx is a failure), 5-second timeout, response read capped at 64 KB, payload capped at 64 KB.
  - `EPS_ENV=dev` (local development and its tests) also allows http and loopback or private addresses, never link-local.
- **Demo receiver:** `POST /v1/public/webhook-sink/{organiserId}` on the core, outside the contract because it verifies the raw body. It is for sample organisers only. It checks the signature with the organiser's endpoint secrets whose URL is the receiver, a 5-minute timestamp window and the id, and keeps the last 50 verified receipts per endpoint; an unverified request is only counted, never stored (review #18), and the receiver takes at most 60 requests a minute per client address. Studio offers it as "Use the demo receiver".

### D6 · Audience
- **Buyers table:** a per-organiser view over paid and issued, non-rehearsal orders that have an email and a buyer that was not erased (`erased:` ids), keyed by email.
- **Consent records:**
  - checkout consents now record the wording shown and the time (`sales.order_consents`, written with the details);
  - a consent question has a `purpose`, set in Studio's questions editor: `marketing` or `other`;
  - a buyer's marketing consent is the one recorded on their latest paid order that asked for it.
- **Lists and export (review #10):** pages of at most 2,000 buyers, keyset-paged on the email (distinct emails first, then their orders aggregated), so every answer stays far under Vercel's 4.5 MB limit and a page never scans the whole history. Every list page and export page is audited (`sales.audience_exports`: who, role, kind `list` or `export`, scope, the server-side cursor, rows) and logged; the audit is append-only (no UPDATE or DELETE grant).
  - The default holds consenting buyers (owner or admin); "every buyer, for service messages" (`scope=all`) is the owner's only, for the list as well as the export.
  - The CSV quotes every cell, doubles quotes, and prefixes `'` to a cell or to any segment after a comma or a semicolon (a Romanian Excel splits on `;`) that starts with `= + - @`, a tab or a carriage return.
- **Consent (review #22):** a marketing consent can never be a required question (Studio refuses it), rehearsal orders never give consent, and a fan withdraws their marketing consent for an organiser from their account page (`POST /v1/me/marketing-consent/withdraw`), recorded with its time.
- **Erasure:** erasure deletes the person's consent rows, and anonymised orders leave the view, so they are in no later export. An export page during an erasure is one consistent read: the next page no longer lists them.

### D7 · Marketplace and payouts
- **Marketplace:**
  - `/marketplace` reads `control.marketplace_events()`, the only cross-organiser read: a SECURITY DEFINER function owned by the new NOLOGIN NOBYPASSRLS role `eps_market_read`, with EXECUTE for `eps_web` only;
  - it returns published (live snapshot), not-ended events of organisers with `marketplace_listed`, with the public snapshot's stripping: no fee settings, organiser amounts or hidden products, in pages of at most 60 (the page shows 30, with next and previous links; review #13);
  - **listing is opt-in (review #13):** `marketplace_listed` defaults to false; the migration lists the sample organisers only, so the e2e and test organisers on previews never appear unless a test turns it on;
  - the data is cached per deployment and refreshed by every publish and listing switch (tag `marketplace`), at most every 5 minutes;
  - the sample organisers' cards carry the sample data label.
- **Payment account (A5, simulated):** `control.payment_accounts` with its history.
  - Owners choose "EPS as merchant" or "your own merchant account" through a simulated connect step that asks for nothing and stores a `sim_acct_...` reference.
  - Payouts are weekly (Monday to Sunday, Bucharest) from the roll-up's net (sales, upgrades and resale fees, rehearsals excluded), `scheduled` until the Wednesday after the week, then `paid (simulated)`.
  - **A paid week is frozen (review #24):** its amount is stored in `sales.payout_weeks` when it is first shown as paid; a later refund of one of its orders appears as an adjustment on the next week, never as a changed past payout.
  - A switch mid-sale applies to weeks that end after it; earlier weeks show the account they went to.

### D8 · Isolation
- Every new table carries `organiser_id`, with row-level security enabled and forced, and composite foreign keys.
- The core checks a growth request's event through `control.events` under the organiser's scope (a new column grant to `eps_core`), so another organiser's event, promoter, code, link or endpoint is not found.
- Cross-organiser reads exist only through narrow SECURITY DEFINER functions:
  - `sales.promoter_stats_link`, `sales.webhook_due` and `sales.rollup_drift`, owned by `eps_sales_index`;
  - `control.marketplace_events`, owned by `eps_market_read`.

  Each has an explicit `search_path`, and EXECUTE goes only to the role that needs it.
- Promoter logins are out of scope: the organiser shares a revocable read-only stats link (`/promoter/<token>`). It is a 128-bit token stored as SHA-256, one per promoter, and replacing or revoking it ends the old one. It shows that promoter's own codes, links and real sales only. A new stats link is shown once, on the page that made it (a server action's answer), never in a redirect URL (review #21). Staff never see codes (owner, admin and finance only; review #23).

## Risks / Trade-offs

- **The roll-up drifts from the orders.** Mitigated by recomputation per order (no counters to double), the 48-hour drift backstop, the cold-start backfill, `Rebuild` and the reconciliation tests.
- **A hot code serialises its holds** (the row lock). Only fans using that code wait, briefly. Plain sales are unaffected.
- **Hot hourly rows at a big on-sale.** Batching turns 100 paid orders into one upsert per key, under one advisory lock per organiser, with the hot rows last; contention stays at the worker replicas.
- **Webhook receivers slow the worker.** Mitigated by a separate consumer group and a continuous sender pool, 2 at once per endpoint, 16 in all, fair claims across organisers, parked deliveries for disabled endpoints, a pending cap per endpoint and 5-second timeouts. Deliveries never block issuing.
- **The rehearsal guard (review #14, recorded):** "another rehearsal runs" now counts only live signs (shuffling, active passes, fans in a pre-queue before opening, or a line whose admitter ticked in the last 2 minutes), so a run that died leaves no stale block. The production checklist re-checks it after the first rehearsal.
- **Polling cost.** One small indexed query per open screen every 2 seconds. The live dashboard's SSE stays for the queue.

## Migration Plan

- **Sales 00009** (in one transaction):
  - takes `ACCESS EXCLUSIVE` on `sales.orders` and `sales.order_lines` first, in that order, with a 5-second lock timeout (cmd/migrate retries on 55P03 and 40P01);
  - adds nullable or constant-default columns and NOT VALID checks, the new tables, policies and functions.
- **Sales 00010** (`-- +goose NO TRANSACTION`):
  - builds the orders indexes CONCURRENTLY (code uses, `paid_at`, the audience);
  - adds the foreign keys to promoters, codes and links NOT VALID, then validates them and the checks.
- **Control 00013:**
  - locks `control.organisers`, `control.events` and `control.checkout_questions` first;
  - adds `events.shops`, `organisers.marketplace_listed`, `checkout_questions.purpose`, the payment-account tables and the marketplace function and role.
  - The core requires control version 13.
- **Existing orders:** they have no shop (the main shop), no attribution and no discount; the cold-start backfill rolls them up.
- **Rollback:** an older build ignores the new columns and tables, and nothing in steps 0–9 reads them.
