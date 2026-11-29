# promoter-hub Specification

## Purpose
Lets an organiser grow sales through influencers, promoters and partners: discount, promo and access codes, tracked links, sales attributed to each, a live leaderboard and a list of commissions owed.

## Requirements

### Requirement: Promoters with codes and tracked links
The system SHALL let an organiser owner or admin create promoters (influencer, promoter or partner) for an event with a commission rate, and give each one or more discount codes and tracked links to the event or one of its shops.

#### Scenario: Create an influencer with a code and a link
- **WHEN** the organiser creates influencer "Ana" with code ANA10 (10% off) and a tracked link
- **THEN** the hub lists Ana with the code, a copyable link of the form `/s/<brand>/<locale>/e/<event>?ref=<slug>` and zero sales
- Test: apps/web/tests/e2e/promoter-hub.spec.ts

### Requirement: Promo and access codes
The system SHALL support plain promo codes and promoters' codes (a percentage or a fixed amount off each eligible unit) and access codes that open an access-only shop or unlock hidden products, each with an optional usage limit and validity window; codes SHALL be 5 to 32 characters, case-insensitive and unique per event, and SHALL be checked on the server at hold time.

#### Scenario: Access code unlocks a presale product
- **WHEN** a fan enters a valid partner access code
- **THEN** the hidden presale product can be held at its all-in price, and without the code it is refused
- Test: services/internal/growth/codes_test.go

#### Scenario: Code used up or expired
- **WHEN** a fan enters a code whose usage limit is reached, whose window has not started or has ended, or that is unknown or stopped
- **THEN** the code is refused with one message for every case ("This code is not valid for this event"), so a guesser cannot tell an unknown code from a used-up one, and the same cart without the code keeps its normal prices
- Test: services/internal/growth/codes_test.go

#### Scenario: A limited code does not slow plain sales
- **WHEN** 200 fans hold with one limited code at the same moment as plain holds without a code
- **THEN** the code's row lock is held only by its own holds, plain holds never wait for it, a hold that waits more than 2 seconds for the code gets a retryable 503 EPS-BUSY, and the code never goes over its limit
- Test: services/internal/growth/codes_test.go

#### Scenario: A late payment over the code's limit
- **WHEN** an order with a limited code expires, gives its use back, another fan uses the code up, and then the first order's payment arrives
- **THEN** the payment is refunded (simulated) with EPS-CODE-USED-UP and the code stays within its limit
- Test: services/internal/growth/code_late_payment_test.go

#### Scenario: Usage limit under concurrent use
- **WHEN** 50 fans apply a code with a limit of 10 at the same moment
- **THEN** exactly 10 holds get the discount, the rest are refused and their stock is released
- Test: services/internal/growth/codes_test.go

#### Scenario: A code racing the last unit
- **WHEN** a hold with a code loses the last unit to another fan
- **THEN** the hold is refused as sold out and the code's use is not taken
- Test: services/internal/growth/codes_test.go

### Requirement: Discount shown all-in before checkout and never below zero
The system SHALL show the discounted all-in price in the cart as soon as a code is applied, so no new amount appears at payment; the discount SHALL come off the face value and the organiser's share, never take the fan's price below the platform fee (and so never below zero), and give add-ons nothing unless the code lists them.

#### Scenario: Discount in the cart
- **WHEN** a fan applies ANA10 to a 539 RON all-in ticket
- **THEN** the hold and the payment are 485.10 RON, with the platform fee unchanged
- Test: services/internal/growth/codes_test.go

#### Scenario: Cart and payment agree
- **WHEN** a fan applies a 10% code in the shop and pays
- **THEN** the cart's all-in total is 10% lower, the checkout charges exactly that total and shows the discount line
- Test: apps/web/tests/e2e/promoter-hub.spec.ts

#### Scenario: A 100% code
- **WHEN** a fan applies a 100% code to a ticket whose fee is passed on
- **THEN** the fan pays only the platform fee and the organiser's share is zero
- Test: services/internal/growth/codes_test.go

### Requirement: Sales attributed to codes and links
The system SHALL attribute each order to at most one promoter, decided once at hold time and stored on the order: a promoter's typed code wins over a tracked link; a plain promo code keeps the link's promoter; among links, the last one clicked within 7 days wins. Resale, upgrade, squad and lottery orders SHALL get no code and no attribution. The attribution SHALL be carried on the order-paid event.

#### Scenario: Link then code
- **WHEN** a fan arrives through Ana's link and then types promoter Bogdan's code before paying
- **THEN** the order is attributed to Bogdan's code
- Test: services/internal/growth/attribution_test.go

#### Scenario: Last click wins
- **WHEN** a fan opens Ana's link and later Bogdan's link for the same event
- **THEN** the shop keeps Bogdan's ref for 7 days and sends it with the hold
- Test: apps/web/tests/unit/promo-links.test.ts

#### Scenario: Expired or unpaid orders
- **WHEN** an order attributed to Ana expires without payment
- **THEN** Ana's sales count does not change
- Test: services/internal/growth/promoter_test.go

### Requirement: Code guessing is limited
The system SHALL count every code attempt first, atomically, per browser session (10), per client address (50, an IPv6 address by its /64) and per event (5,000) in a 10-minute window, refuse an attempt over any limit with 429 EPS-CODE-RATE before looking the code up, and take an attempt off the counters again when its code was right, used up or outside its dates.

#### Scenario: Too many wrong codes
- **WHEN** a client tries 10 wrong codes within 10 minutes
- **THEN** its next code check is refused with EPS-CODE-RATE
- Test: services/internal/growth/guard_test.go

#### Scenario: The limit at the API
- **WHEN** a session sends more wrong codes to the cart check than its limit
- **THEN** the core answers 429 EPS-CODE-RATE with retryAfter 600, and right codes from the session never count
- Test: services/internal/api/growth_guard_test.go

### Requirement: Live leaderboard
The system SHALL show a leaderboard per event ranking promoters by tickets sold and then net revenue, updating within 3 seconds of each attributed paid order; simulator sales SHALL appear there (labelled, with the Simulated filter) and never in commission.

#### Scenario: Leaderboard ranks by tickets
- **WHEN** Bogdan's links sell 3 tickets and Ana's 1
- **THEN** the leaderboard lists Bogdan first with 3 tickets, then Ana with 1
- Test: services/internal/growth/promoter_test.go

#### Scenario: Leaderboard moves live
- **WHEN** a fan pays through Ana's link and code while the hub is open
- **THEN** Ana's ticket count rises without a reload
- Test: apps/web/tests/e2e/promoter-hub.spec.ts

#### Scenario: Simulated fans through tracked links
- **WHEN** the simulator runs with tracked links' refs and a share of fans
- **THEN** that share of its fans send the refs with their holds
- Test: services/internal/simulation/refs_internal_test.go

#### Scenario: Simulated sales on the leaderboard
- **WHEN** the organiser picks a promoter's tracked link in the simulator panel and a rehearsal run ends
- **THEN** with the Simulated filter on, that promoter's leaderboard tickets have risen, and the promoter owes no commission for them
- Test: apps/web/tests/e2e/simulator-run.spec.ts

#### Scenario: A tracked link alone attributes the sale
- **WHEN** a fan on a phone arrives through a promoter's link, browses the plain event page and buys without a code
- **THEN** the sale is that promoter's
- Test: apps/web/tests/e2e/promoter-hub.spec.ts

### Requirement: Promoter payouts list
The system SHALL compute, per promoter, the commission owed (commission rate × attributed paid, non-refunded net, rounded down) less what was marked paid; marking paid SHALL be a record only that moves no money, and a refund after a payout SHALL show as an amount to recover.

#### Scenario: Commission owed
- **WHEN** Ana has 10% commission and 943.24 RON attributed net revenue
- **THEN** the payouts list shows 94.32 RON owed to Ana; after mark paid it is zero, and a refund of one of her orders then shows 47.16 RON to recover
- Test: services/internal/growth/promoter_test.go

### Requirement: Read-only promoter stats link
The system SHALL let the organiser share a revocable read-only link that shows one promoter only their own codes, links and real sales.

#### Scenario: Revoked link
- **WHEN** the organiser revokes Ana's stats link, or makes a new one, and someone opens the old link
- **THEN** the page refuses access and shows no figures
- Test: services/internal/growth/promoter_test.go

#### Scenario: Stats page in the browser
- **WHEN** a visitor opens Ana's stats link and the organiser then revokes it
- **THEN** the page shows Ana's sales, and after the revocation it is not found
- Test: apps/web/tests/e2e/promoter-hub.spec.ts
