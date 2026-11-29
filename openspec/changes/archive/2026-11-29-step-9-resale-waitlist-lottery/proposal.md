# Proposal

Step 9: Face-value resale, self-filling waitlist, lottery and upgrades

- **Demo act:** Act 3 (a fan resells a ticket at face value: the old QR dies at the door, the buyer gets a new one), with the lottery and waitlist shown briefly as Act 2 alternatives to the click race.
- **Features:** F6 transfer and resale at face value (Real), E10 waitlist that fills itself (Thin), E9 pre-registration and lottery sale (Thin), C7 upgrades (Thin).
- **Decisions:** O5 and the step 7 reissue primitive (new code, old one revoked), O3 (order and payment states), O6 (EPS Wallet ledger for seller payouts), P1 (sale snapshots), P3 (event stream), E5/E6 from step 5 (bot scores and caps per person).

## Why

NIBIRU's tickets are named and cannot be transferred or resold (teardown section 5), so fans who cannot go lose their money or turn to touts with copies of the same barcode. TicketSwap, Ticketmaster and Tomorrowland show the fix: resale inside the platform at no more than face value, with the seller's barcode cancelled and a new one issued. On-sale day can also be fairer than a race: a lottery after pre-registration (Tomorrowland, Ticketmaster Ticket Request), and a waitlist with a pre-authorised card that takes returned tickets automatically (Shotgun, TicketSwap Auto buy). Upgrades (GA to VIP) are revenue NIBIRU's API already hints at.

## What Changes

- Organisers set a resale policy per event (on or off, opening, closing before the start, published resale fee). Fans list a ticket at no more than its face value (the ticket is paused while listed, so it is never both usable and sold), or transfer it free to a signed-in friend by link or email; on a sale or transfer the old generation is revoked and the new holder gets a new code and personalises it again. The seller is paid out to their EPS Wallet (simulated), in the same transaction.
- A waitlist per sold-out product: the fan pre-authorises a card (simulated) for a window they agree to; a resale listing of that product goes automatically to the first person who can pay it, and on a failed capture to the next.
- Lottery sale moments: registration in a window, one entry per person (account and verified email), a verifiable random draw, single-use access codes for winners, and Draw next for codes that expire unused.
- Upgrades: an Upgrade button on a ticket that charges the difference plus the organiser's upgrade fee and reissues the ticket as the better product, returning the original unit to sale.

## Capabilities

### New Capabilities
- `resale`: resale policy, face-value cap, listing, buying a resale ticket, transfer to a friend, reissue and re-personalisation, seller payout.
- `waitlist`: joining with a simulated pre-authorisation, automatic allocation of returned and resold tickets, leaving.
- `lottery-sales`: pre-registration, the draw and winners' access codes.
- `upgrades`: upgrade paths, paying the difference and reissuing the ticket.

### Modified Capabilities
- None.

## Impact

- **Go (services/):** `resale`, `waitlist`, `lottery` and `upgrade` packages; resale and upgrade orders completed inside `checkout.Complete`; a lottery access gate in the checkout; the waitlist allocator in the worker; sales-schema tables (listings, transfers, waitlist entries, lottery moments and registrations) under row-level security; outbox events `resale.listed`, `resale.sold`, `ticket.transferred`, `lottery.drawn`, `ticket.upgraded`.
- **Fake providers (cmd/fakepsp):** an authorise / capture / void path for waitlist pre-authorisations (simulated, no card data).
- **Next.js (apps/web):** resale, transfer and upgrade actions on the live ticket, the transfer accept page, a resale section and the waitlist on the storefront product, the lottery page, Studio's resale and upgrade settings and Lottery tab; RO and EN. The resale policy and upgrade paths are compiled into the sale snapshot (control migration 00012).
- **Contract:** new paths in `api/openapi.yaml`.

## Status

Done. Merged as `ccf04e7` (PR #11, squash).

**What was built:**
- **Face-value resale and free transfers (Real):**
  - Resale policy per event lives in the snapshot: on or off, opening time, closing at least 60 minutes before the start, and a published fee.
  - Listings are capped at face value on the server and in the database.
  - A listed ticket is paused: it shows no code and the door refuses it.
  - The resale order completes inside `checkout.Complete` in one transaction: ticket lock, re-check, reissue with the old generation revoked, and a balanced payout to the seller's EPS Wallet. A late or invalid success is refused.
  - Resale orders take a single full payment: no instalments and no wallet.
  - A worker sweep withdraws unsold listings at close and makes their tickets usable again.
  - Transfers go by a 128-bit hashed, expiring link, with an optional email binding. Accepting requires an account and room under the cap, and a ticket can be transferred at most 3 times.
  - Currency and provider checks fail closed.
- **Waitlist (Thin):**
  - The simulated provider pre-authorises; the authorise, capture, void and refund calls check the merchant.
  - The worker claims each resale listing atomically and captures at most the authorised amount, and only inside the fan's window.
  - A fan keeps their place on errors that are not theirs; their place ends only on their cap or a definite decline.
  - Card payment is refused on allocation orders.
  - The panel refreshes itself and the copy is honest. A labelled one-unit sample product makes the waitlist demoable.
- **Lottery (Thin):**
  - The SHA-256 of the seed is published at creation.
  - Registration is one per account and one per canonicalised email. All entries from an address with more than 3 are flagged.
  - The registration list is sealed and its hash published before the draw.
  - The rank is HMAC(seed, SHA-256(lottery id ‖ account id)); the draw is batched, and 100k registrations draw in about 7 s.
  - The published order is paged with an immutable cache.
  - Winners get a 100-bit, account-bound, single-use code, checked inside the order's insert transaction per product and day.
  - Draw next counts the paid quantity; End returns the product to normal sale.
  - The shop links the lottery product to its lottery.
- **Upgrades (Thin):**
  - Price: max(0, target ladder price − face value) + fee, in one full payment.
  - Refused for targets that a lottery holds or that are outside their window; upgrades close when resale closes.
  - Reissue keeps the name. The original unit's return is recorded in the paid transaction, and rebuild and chained upgrades are safe.
  - A database trigger refuses ticket inserts for non-sale orders, so a rollback can't mint tickets.
- **Door and erasure:**
  - A revoked generation reads "transferred or replaced" before the time window is checked.
  - "Admitted before listing" is bounded by the device's last sync.
  - Erasure voids waitlist pre-authorisations, clears transfer recipients and keeps the lottery email hash.
- **Studio:** resale, upgrade and lottery settings; a "Resale and upgrades" figures panel; lottery code counts and the sealed hash; Info logs for draw, Draw next, end, seal and payout.

**Deviations:**
- A listed ticket is paused (safer than "the seller's code works until sold").
- Only resale listings feed the waitlist, and the copy says so.
- The waitlist is FIFO with no bot flag.
- Flagged lottery entries are drawn last. Recorded risk: fans behind one shared address (CGNAT) are flagged together.
- The operator holds the seed until the draw; this is mitigated by entry-based ranks and the sealed list.
- Lottery and squads are mutually exclusive.
- Buying a resale listing of a lottery product is allowed as the secondary market.
- Accepted transfers are checked against the cap at acceptance but add no cap-ledger row.

**Checks run:**
- **Locally:**
  - Go: 31 packages, 455 test functions, including the reviewers' ported `TestReview*` reproductions.
  - Vitest: 375 tests.
  - Playwright: 142 passed, 38 skipped, with new `resale.spec.ts`, `lottery.spec.ts` and phone-RO `waitlist.spec.ts`.
  - Also clean: tsc, eslint, next build, helm, actionlint, contract drift, `openspec validate --all --strict`, and the Vercel ignore tests.
- **Three adversarial reviews in parallel:**
  - correctness: 1 high, 7 medium, 9 low;
  - security and fraud: 1 high, 5 medium, 9 low;
  - spec, scale and demo: 3 high, 7 medium, 5 low.

  The highs were:
  - instalments on resale and upgrade orders;
  - racing waitlist allocators;
  - upgrades getting round a lottery;
  - the old QR at the door showing "expired";
  - resale never closing.

  These were consolidated into 32 items, all fixed or recorded. The PR body maps each item to its commit.
- **PR CI:** all 17 checks pass on `f14b5a0`, including the deployed e2e run.
- **My Playwright walkthrough on the preview:**
  - Seller on desktop EN lists at face value (552.48 RON; payout 537.48 RON shown before listing). A buyer on a phone in RO sees the listing at once and pays; the ticket is issued in about 9 s. The seller sees "You sold this ticket" and the wallet payout.
  - The door refuses the seller's old code as "This ticket was transferred or replaced" and admits the buyer's new code.
  - A transfer link opens for a guest with "Sign in to accept".
  - The GA → VIP upgrade in RO is issued as VIP with the name kept. The friend accepts a transfer, and the sender's old code is dead.
  - Studio lottery on desktop and phone RO:
    - VIP shows "Sold by lottery · Register for the lottery", and the upgrade into VIP is hidden while the lottery is on.
    - The draw publishes the commitment, the sealed list hash and the seed.
    - The winner buys with the code, and the lottery is ended.
  - No console errors and no horizontal scroll.
- **Production:**
  - Deploy run 20 is green, with migrations sales 00007 and 00008 and control 00012.
  - In Studio, resale was switched on for Galaxia 2027 (fee 15 RON, closing 120 minutes before the start), the GA → VIP path was added (20 RON), and NIBIRU Festivals was republished.
  - The production Playwright smoke passed: list at face value, buy on a phone in RO, the payout in the seller's wallet, a transfer link, the GA → VIP upgrade issued, the transfer accepted, and the old code dead. There were no console errors.
  - The door scene was verified on the preview only: the production door window opens 7 days before the July 2027 event.
