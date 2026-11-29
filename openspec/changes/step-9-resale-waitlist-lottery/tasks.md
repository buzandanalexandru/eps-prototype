# Tasks

## 1. Schema, contract and settings

- [x] 1.1 Add sales migration 00007 (resale listings, transfers, waitlist entries, lottery moments and registrations; order kinds and the ticket's face value; the resale fee account; SECURITY DEFINER functions owned by `eps_sales_index`) and control migration 00012 (the event's resale policy and upgrade paths), locking the existing tables first; verify `internal/db` migration tests, the tenancy schema test (organiser id, forced RLS on every table) and `services/internal/resale/isolation_test.go` (another organiser reads none of the rows).
- [x] 1.2 Add the 21 resale, transfer, waitlist, lottery and upgrade operations to `api/openapi.yaml` and regenerate the Go stubs and the TypeScript types; verify both builds and `scripts/check-contract-drift.sh`.
- [x] 1.3 Compile the resale policy and upgrade paths into the sale snapshot on publish (`rules.resale`, `rules.upgrades`, JSON Schema updated) and add their EPS Studio cards and the Lottery tab; verify `services/internal/resale/policy_test.go` (off, closed, not open), `apps/web/tests/unit/snapshot-compile.test.ts` and `apps/web/tests/e2e/lottery.spec.ts`.

## 2. Face-value resale and transfer (Real)

- [x] 2.1 Face value on the ticket (the order line's price, raised by upgrades); listing with the cap and the eligibility rules, the paused listed ticket, delist, and the door entry that closes a listing; verify `services/internal/resale/listing_test.go`.
- [x] 2.2 Buying a listing (a resale order holding the listing, completion through `checkout.Complete`'s Special: reissue with cleared personalisation, `resale.sold`), refund when the ticket can no longer change hands, a late payment after another buyer took it, caps; verify `services/internal/resale/sale_test.go` (completes, declined and expired, two buyers, late payment, cap).
- [x] 2.3 Post the seller payout to the EPS Wallet ledger in the same transaction, with a reconciliation check; verify `services/internal/resale/payout_test.go` (entries sum to zero, no payout when the reissue cannot happen).
- [x] 2.4 Transfer by link or email (pending, cancel, accept signed in, reissue, link guessing limited); verify `services/internal/resale/transfer_test.go`.
- [x] 2.5 Sell, Delist, Transfer and the sold and transferred states on the live ticket and the trip wallet, the transfer accept page, the storefront resale section with face-value labels, in RO and EN; verify `apps/web/tests/e2e/resale.spec.ts` (payout preview, storefront section, reissue, old code rejected and new code accepted on the door page, transfer in Romanian).

## 3. Waitlist (Thin)

- [x] 3.1 Add authorise, capture, void and refund of a capture to the fake providers (simulated, no card data) and the payments adapter; verify `services/internal/fakepsp/auth_test.go`.
- [x] 3.2 Join (pre-authorisation, sold-out check, cap, position), leave (void); verify `services/internal/waitlist/join_test.go`.
- [x] 3.3 Allocation in the worker for new listings (first call, hold for the head, capture, completion, next on failure, release to the shop, expired windows, interrupted allocations); verify `services/internal/waitlist/allocate_test.go`.
- [x] 3.4 The waitlist join and leave panel on sold-out products with the fan's position, in RO and EN; verify by manual check on the preview.

## 4. Lottery (Thin)

- [x] 4.1 Lottery moments with seed generation and the published commitment, and registration (one per account and email, window, cap, client-address flag); verify `services/internal/lottery/register_test.go`.
- [x] 4.2 The draw (HMAC ranking, flagged last, idempotent, published seed and order) and Draw next for unused codes; verify `services/internal/lottery/draw_test.go`, including a recompute from published data and 5,000 registrations.
- [x] 4.3 Single-use account-bound access codes through the new checkout access gate; verify `services/internal/lottery/codes_test.go`.
- [x] 4.4 The lottery page (register, commitment, result, code and Buy), the organiser's Lottery tab, in RO and EN; verify `apps/web/tests/e2e/lottery.spec.ts` and a manual check of the draw on the preview.

## 5. Upgrades (Thin)

- [x] 5.1 Upgrade pricing, target hold, payment and reissue with the original unit returned and face value updated; verify `services/internal/upgrade/upgrade_test.go` (GA to VIP, VIP sold out, blocked tickets).
- [x] 5.2 The Upgrade buttons on the live ticket with the all-in price, in RO and EN; verify `apps/web/tests/e2e/resale.spec.ts` (upgrade).

## 6. Ship (CLAUDE.md loop)

- [x] 6.1 Run the step's Go tests and web tests, then the full suite once; verify all pass locally.
- [ ] 6.2 Open a PR from `step-9-resale-waitlist-lottery` to `main`; verify CI is green and the Vercel, Neon and DOKS previews are deployed.
- [ ] 6.3 Run the three adversarial reviewers in parallel (correctness: listing and delist races, reissue versus payment failure, waitlist capture failures, idempotent draw; security and data: cap bypass through the API, payout and ledger integrity, transfer link guessing, lottery seed handling, organiser isolation; spec and scale: every scenario tested, allocation and draw at 100k registrations); verify each report is in the PR.
- [x] 6.4 Fix every confirmed finding or record in the PR why it is rejected, and re-run the affected tests; verify the PR lists each finding with its outcome.
- [ ] 6.5 Run Playwright against the deployed preview URL on desktop and phone, RO and EN, no console errors and no horizontal scroll: resale at face value end to end, and on a phone viewport the door page admitting the buyer's new rotating QR while rejecting the seller's old code; plus API checks (listing above face value refused) against the deployed Go core; verify the run passes and its report is linked in the PR.
- [ ] 6.6 Squash-merge when CI is green, findings are fixed and the deployed tests pass; verify the merge commit on `main`.
- [ ] 6.7 Run the Playwright smoke test against production (list a sample ticket at face value, see it on the storefront, delist it); verify it passes.

## Workflow follow-up

- Archive with `/opsx:archive`: merge the deltas into `openspec/specs/`, add `## Status` to proposal.md (what was built, deviations, checks with results) and tick step 9 in `docs/planning/build-plan.md`.
- Verify the archived specs validate with `npx openspec validate --all --strict`.
