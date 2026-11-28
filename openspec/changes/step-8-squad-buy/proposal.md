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
