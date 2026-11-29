# Tasks

## 1. Schema, contract and settings

- [x] 1.1 Add sales-schema migration 00006 for `squads` and `squad_seats` (state, token hash, payer, current order, hold, display name, deadline, cover and claim) with `organiser_id`, row-level security enabled and forced and composite foreign keys, plus `orders.squad_id` and the SECURITY DEFINER lookups owned by `eps_sales_index`; verify the migration applies on testcontainers Postgres (every squad test), the organiser rule passes (`services/internal/tenancy/schema_test.go`) and another organiser cannot read a squad (`TestSquadsAreOrganiserScoped` in `services/internal/squad/create_test.go`).
- [x] 1.2 Add squad paths (create, get, replace link, release, cover, link view, join, claim) and `squadId` on `OrderView` to `api/openapi.yaml` and regenerate types and stubs; verify both builds pass and `scripts/check-contract-drift.sh` reports the generated files in sync.
- [x] 1.3 Add the squad switch and window per event (control migration 00011, Studio's event page) and compile them into the snapshot as `rules.squad` (schema `api/schemas/sale-snapshot.v1.json`, Go `snapshot.Rules`); verify `services/internal/squad/create_test.go` (switched off, window from the snapshot), `apps/web/tests/unit/snapshot-compile.test.ts` (in the snapshot only after a publish, absent when off, range checked) and the Studio case of `apps/web/tests/e2e/squad-buy.spec.ts`. Deviation: per event in the snapshot, not in step 5's sale settings (design D11).

## 2. Group hold and activation

- [x] 2.1 Implement squad creation: N within the product's and the sale's maximum per order and the leader's cap (one cap entry per seat), queue pass check, all-or-nothing seat holds, the leader's own order, seats with token hashes, `squad.created`, idempotency key; verify `create_test.go` (squad of four, not enough stock, over cap, no pass, squad and solo share the cap, double click, simulated fan).
- [x] 2.2 Implement activation on the leader's payment (seats held until the squad deadline, cap entries extended) and expiry of a forming squad (every unit released); verify `services/internal/squad/lifecycle_test.go`.

## 3. Seats and paying a share

- [x] 3.1 Implement seat links (128-bit tokens derived from `ORDER_LINK_KEY`, stored hashed, replace, release early, leave, rate-limited unknown lookups, tokens folded in logs and route labels); verify `services/internal/squad/seats_test.go` and `services/internal/httpx/logpath_test.go`.
- [x] 3.2 Implement joining and paying a share: the seat handed over to a fresh one-unit order at the locked price under the squad's row lock, the payer's cap, the 10-minute lock, the normal checkout's payment (idempotency, instalments, decline back to open); verify `services/internal/squad/pay_test.go` (full, instalments, declined, over cap, two payers, a press after the seat moved on, double click, price step-up).
- [x] 3.3 Mark seats paid after the seat order's payment (core hook and the worker's sweep) and write `squad.seat_paid` and `squad.completed` once; verify the completion case in `lifecycle_test.go`.

## 4. Deadline, cover and claim

- [x] 4.1 Implement the deadline: unpaid seat orders expired and released, a payment in progress keeping its seat up to the attempt limit, `squad.expired`, automatic refund of late confirmations (`checkout.Complete`), and the worker's squad sweep every 2 s (Postgres, `sales.squads_due`); verify `services/internal/squad/expiry_test.go` (two of four, in flight, late confirmation, worker down, no double release). Deviation: no Redis sorted set (design D2).
- [x] 4.2 Implement leader cover (one order per covered seat, ticket to the leader) and claim through `tickets.ReissueTx` (signed in, cap ledger moved, never moved back by `claimTx`); verify `services/internal/squad/cover_test.go` (cover, claim, cover racing a friend). Deviation: one order per covered seat (design D6).
- [x] 4.3 Implement the squad views with the privacy rules (leader: states, names, links; members and links: states and the leader's name) and erasure of squad names; verify `services/internal/squad/status_test.go`. Deviation: no Redis cache of the status (design D10).

## 5. Screens

- [x] 5.1 Add "Buy as a squad" to the event page's ticket picker (only when switched on, one ticket product, 2 to 10) and the start form on the squad page; verify `apps/web/tests/unit/ticket-picker.test.ts` and `apps/web/tests/e2e/squad-buy.spec.ts`.
- [x] 5.2 Build the leader page `/s/[brand]/[locale]/squad?id=` (seats, copy and share buttons, replace link, release, cover, countdown, 3-second polling) in RO and EN; verify the leader part of `apps/web/tests/e2e/squad-buy.spec.ts`.
- [x] 5.3 Build the friend page `/s/[brand]/[locale]/squad?join=` (share price, deadline, progress, pay my share or first instalment, forming, taken, released, refunded states, claim for covered seats) in RO and EN; verify `squad-buy.spec.ts` with a leader on desktop and three friends on phone viewports (two pay, one is covered then claims, each names their ticket) and the Romanian case.

## 6. Ship (CLAUDE.md loop)

- [x] 6.1 Run the step's Go tests and web tests, then the full suite once; verify all pass locally.
- [ ] 6.2 Open a PR from `step-8-squad-buy` to `main`; verify CI is green and the Vercel, Neon and DOKS previews are deployed.
- [ ] 6.3 Run the three adversarial reviewers in parallel (correctness: seat races, deadline versus in-flight payments, late webhooks, hold hand-overs, sweep idempotency; security and data: link guessing, cap gaming, refunds and ledger integrity, organiser isolation, what the leader can see; spec and scale: every scenario tested, stock held by squads during a 100k on-sale, expiry load); verify each report is in the PR.
- [ ] 6.4 Fix every confirmed finding or record in the PR why it is rejected, and re-run the affected tests; verify the PR lists each finding with its outcome.
- [ ] 6.5 Run Playwright against the deployed preview URL on desktop and phone, RO and EN, no console errors and no horizontal scroll: the full squad of four, each friend naming their ticket (the door's admission of a live code and refusal of a screenshot is `door-scanning.spec.ts` in the same run); plus API checks of squad endpoints against the deployed Go core; verify the run passes and its report is linked in the PR.
- [ ] 6.6 Squash-merge when CI is green, findings are fixed and the deployed tests pass; verify the merge commit on `main`.
- [ ] 6.7 Run the Playwright smoke test against production (switch squad buy on for the sample event and publish, start a squad of two, the friend pays from the link, both tickets in their wallets); verify it passes.

## Workflow follow-up

- Archive with `/opsx:archive`: merge the delta into `openspec/specs/`, add `## Status` to proposal.md (what was built, deviations, checks with results) and tick step 8 in `docs/planning/build-plan.md`.
- Verify the archived specs validate with `npx openspec validate --all --strict`.
