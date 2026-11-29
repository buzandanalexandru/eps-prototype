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
