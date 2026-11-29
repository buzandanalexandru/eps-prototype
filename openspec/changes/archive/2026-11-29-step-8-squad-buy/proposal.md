# Proposal

Step 8: Squad buy

- **Demo act:** Act 3 (headline: four friends, one group hold, each pays their own share from a link on their own phone, then each names their own ticket).
- **Features:** F1 squad buy (Real, headline).
- **Decisions:** O7 (squad buy as a group hold), built on O2 (timed holds), O3 (order and payment states), P1 (sale snapshots), P3 (event stream), U1 (guests and JWTs), O5 and the step 7 reissue primitive.

## Why

Groups go to festivals together, but every platform makes one person pay for everyone and chase friends for money afterwards (Ticketmaster split pay comes only after the fact; NIBIRU has none). During a hot on-sale, the friend who gets through the queue also has minutes to decide for the whole group. Squad buy lets the friend who gets through hold tickets for everyone, while each friend pays their own share, or the first instalment, from their own phone. It is the feature nobody else has, and it closes the three-act demo.

## What Changes

- A squad leader takes one group hold for N tickets of a product (2 to 10, within the sale's caps and the leader's cap) and pays their own share first on the normal checkout; the squad then holds its seats for the squad window the organiser set for the event.
- Each seat gets its own unguessable link. A friend opens it, with or without an account, sees the all-in share price (locked at hold time), the deadline and the squad's progress, gives a first name and pays their share or first instalment through the normal checkout.
- Each paid seat is its own order linked to the squad, so issuing, the status page and the trip wallet work as for any order; the friend holds and personalises their own ticket.
- At the deadline, unpaid seats go back to stock, unless the leader covers them first (each as its own payment); a covered seat can be claimed by the friend later, which reissues the ticket to them.
- A live squad page for the leader and friends; a late payment for a released seat is refunded automatically (simulated).

## Capabilities

### New Capabilities
- `squad-buy`: group holds, seat links, paying a share, squad deadline and release, leader cover and claim, squad status, and the rules squad buy adds on top of holds, caps, the queue and payments.

### Modified Capabilities
- None. (Squad buy's rules on holds, caps and the queue are written in `squad-buy`, per spec-map.md.)

## Impact

- **Go (services/):** a `squad` package (create, view, link view, join, leave, replace link, release, cover, claim, settle, the worker's sweep); checkout primitives for seat orders (`HandOverTx`, `ReserveSeats`, `SquadUnit`, the late-refund rule in `Complete`); the gate's cap entries per seat and `BeforeSeat`; the orphan sweep and the reconciler find a squad seat's current order by its hold; erasure clears squad names; sales migration 00006 (`orders.squad_id`, `squads`, `squad_seats` under row-level security, SECURITY DEFINER lookups); outbox events `squad.created`, `squad.seat_paid`, `squad.completed`, `squad.expired`.
- **Next.js (apps/web):** "Buy as a squad" on the event page's ticket picker, the squad page `/s/[brand]/[locale]/squad` (`?start=…` to start, `?id=<squad>` for the leader and members, `?join=<token>` for a friend), a squad note on the checkout page, the squad switch and window on Studio's event page, RO and EN; control migration 00011 and `rules.squad` in the snapshot.
- **Contract:** squad paths under `/v1/shop/` in `api/openapi.yaml`, `squadId` on `OrderView`, `rules.squad` in `api/schemas/sale-snapshot.v1.json`.
- **Secrets:** none new (seat links are derived from `ORDER_LINK_KEY`).

## Status

Done. Merged as `0905c7e` (PR #10, squash).

**What was built:**
- **Squads:** a squad of N is N one-unit seat orders. Each seat's hold never moves, and `HandOverTx` gives the seat to a joining friend's own order.
- **Paying:**
  - Each friend pays only their own share.
  - Unpaid seats go back on sale at the deadline and are never charged to the leader. A payment already in progress keeps its seat.
  - The leader may cover a seat explicitly. The seat gets a fresh link only the leader sees, and a claim by anyone other than the friend who last took the seat needs the leader's "Give it to …".
- **Queue and caps:**
  - The leader's pass admits the group, and unpaid seats count against the leader's cap until someone else pays.
  - Friends' caps are checked at join, at payment and at claim, falling back to the per-account maximum without sale moments. Claimed tickets count for the claimant.
  - Bot defence and OTP apply to joins, which are rate-limited.
  - One live squad per leader per sale moment.
  - The window is capped at 60 minutes while a waiting room is on.
- **Locks:** one lock order, squad row before order row.
- **Polling:** one transaction with a version check (304), no polling on hidden tabs, back-off once paid.
- **Organisers:** squad tiles on the live dashboard, Info logs per transition, the event-level switch and window in Studio.
- **Step 5 fix:** an inventory liveness issue under concurrent resizes (`ensure` bounded by the 15 s lock wait, no re-split to a stale capacity).

**Deviations (design D1–D11 and "Review decisions"):**
- The switch and window live per event in the snapshot, not in sale settings.
- No Redis deadline schedule: a Postgres sweep with `SKIP LOCKED`.
- One order per covered seat.
- Claims require an account.
- Residual risk recorded: sock-puppet friends each have their own cap.

**Checks run:**
- Locally:
  - Go: 27 packages ok.
  - Vitest: 369 tests.
  - Playwright: 138 passed, 31 skipped, 1 test-only retry fix for a cached page right after a republish.
  - tsc, eslint, next build, helm, actionlint, contract drift, `openspec validate --all --strict` and the Vercel tests are clean.
- Three adversarial reviews, run in parallel:
  - correctness: 2 high, 3 medium and 4 low, plus a step 5 inventory liveness finding;
  - security and fraud: 3 medium and 7 low;
  - spec, scale and demo: 5 medium and 7 low.
  
  All fixed and none rejected. Reproduction tests were ported as regressions, and the PR body maps each finding to its commit.
- PR CI: all 17 checks pass on `e957e27`, including the deployed e2e run. The flaky step 5 `TestCommitsAlongsideResizes` passed 6 of 6 under CPU load after the fix.
- Independent Playwright walkthrough on the preview:
  - the leader on desktop EN, a friend on a phone EN, a friend on a phone RO;
  - the board updated in 0.8 s;
  - the leader's own cover showed "Your payment in progress" with "Continue to payment";
  - the deadline copy is honest in both languages;
  - the old shared link was refused after the cover;
  - the squad completed;
  - no console errors and no horizontal scroll.
- Production:
  - Deploy run 18 is green.
  - Squad buy was switched on for Galaxia 2027 in Studio, and NIBIRU Festivals was published again.
  - Production Playwright smoke: the start page states the 30-minute window and that unpaid spots are never charged to the leader. The leader paid (issued). The friend joined from the link on a phone in RO and paid. The board ended "complete, 2 of 2 paid", and the friend's order was issued. No console errors.
