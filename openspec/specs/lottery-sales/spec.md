# lottery-sales Specification

## Purpose
Lets an organiser sell high-demand tickets by pre-registration and a verifiable random draw instead of a race, with single-use access codes for the winners.

## Requirements

### Requirement: Organiser creates a lottery sale moment
An organiser SHALL be able to create a lottery sale moment for a product of an event on sale (never a rehearsal) with a registration window, the number of tickets to allocate, a maximum per registrant and a purchase window for winners. From creation, the commitment to the draw's random seed (its SHA-256) MUST be shown on the lottery page, and the seed MUST stay secret until the draw. While the lottery is on, its product MUST be sold only with a winner's access code.

#### Scenario: Create a lottery
- **WHEN** the organiser creates a lottery for 1,000 GA passes, maximum 2 per person, with registration open for 7 days
- **THEN** the lottery page shows the window, says registration does not guarantee a ticket, and shows the seed commitment; the draw gives exactly 1,000 passes, at most 2 per person
Test: apps/web/tests/e2e/lottery.spec.ts, services/internal/lottery/draw_test.go

#### Scenario: The commitment matches the seed
- **WHEN** a lottery is created
- **THEN** its published commitment is the SHA-256 of its stored seed, and the seed is not shown
Test: services/internal/lottery/register_test.go

#### Scenario: The product is not on normal sale
- **WHEN** someone tries to buy a product a lottery holds without a code, through a squad or as an upgrade
- **THEN** the hold is refused as sold by lottery, and the shop's card says "Sold by lottery" with a link to the lottery
Test: services/internal/lottery/register_test.go, services/internal/lottery/lottery_review_test.go

#### Scenario: One live lottery per product and day
- **WHEN** an organiser creates a second lottery for a product and day a live lottery already holds
- **THEN** it is refused; after the first ends, a new one works and its winners buy
Test: services/internal/lottery/lottery_review_test.go

### Requirement: One registration per person
A signed-in fan with a verified email SHALL be able to register once per lottery (one per account and one per email), for up to the maximum per registrant and within their cap per person, only during the registration window.

#### Scenario: Register twice
- **WHEN** a fan who has registered tries to register again, or with another account that has the same verified email (whatever its +tag or Gmail dots)
- **THEN** the second registration is refused and the first one is shown
Test: services/internal/lottery/register_test.go, services/internal/lottery/lottery_review_test.go

#### Scenario: Window closed
- **WHEN** a fan tries to register after the window has closed
- **THEN** the registration is refused
Test: services/internal/lottery/register_test.go

#### Scenario: Within the cap per person
- **WHEN** a fan who may buy only one more ticket for the event registers for two
- **THEN** they are registered for one
Test: services/internal/lottery/register_test.go

### Requirement: Verifiable draw run once
After registration closes, the list MUST be sealed (its hash published) before the organiser runs the draw once. Each rank MUST be HMAC-SHA256 keyed by the committed seed over the registration's entry (SHA-256 of the lottery and the account id), ascending, with every registration from a client address with more than 3 ranked last; winners are taken in order. The seed and the list MUST be published, a page at a time, to recompute; a second run returns the same result.

#### Scenario: Draw allocates winners
- **WHEN** 100,000 fans registered for 1,000 passes and the organiser presses Draw
- **THEN** winners are taken in rank order until 1,000 passes are allocated, and the seed, which matches the commitment, is published with the order a page at a time
Test: services/internal/lottery/draw_test.go

#### Scenario: The sealed list
- **WHEN** registration has closed and the list is sealed
- **THEN** its hash is published before the draw, and the published order hashes to it
Test: services/internal/lottery/draw_test.go

#### Scenario: A fan's own entry
- **WHEN** a registered fan opens the lottery page
- **THEN** they see their public entry, and after the draw their position
Test: services/internal/lottery/lottery_review_test.go

#### Scenario: Recompute the draw
- **WHEN** the published seed and registration IDs are run through the published ranking
- **THEN** the same order of winners results
Test: services/internal/lottery/draw_test.go

#### Scenario: Draw pressed twice
- **WHEN** the organiser presses Draw a second time
- **THEN** the stored result is shown and nothing is redrawn
Test: services/internal/lottery/draw_test.go

### Requirement: Winners buy with a single-use access code
Each winner SHALL get a single-use access code (100 bits, stored only as its hash) bound to their account, for their quantity, valid for a purchase window, which unlocks the product in the normal checkout; a code holds one live order at a time and is spent once that order is paid. Fans who did not win MUST be told so.

#### Scenario: Winner buys
- **WHEN** a winner enters their code at checkout within the window
- **THEN** the product is unlocked for their quantity and the code cannot be used again
Test: services/internal/lottery/codes_test.go

#### Scenario: Code used by another account
- **WHEN** someone else signs in and enters a winner's code
- **THEN** the code is refused
Test: services/internal/lottery/codes_test.go

#### Scenario: Not drawn
- **WHEN** a registrant who was not drawn opens the lottery page
- **THEN** it says they were not drawn, with no code
Test: services/internal/lottery/codes_test.go

### Requirement: Unused codes go to the next registrants
The tickets of codes that expired unused SHALL go to the next registrants in the published order when the organiser presses Draw next. Ending the lottery MUST put the product back on normal sale.

#### Scenario: A winner does not buy
- **WHEN** a winner's code expires unused and the organiser presses Draw next
- **THEN** the next registrant in the published order gets a code for those tickets, and ending the lottery returns the product to normal sale
Test: services/internal/lottery/draw_test.go
