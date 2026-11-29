# Spec Delta

## Purpose

Lets an organiser sell high-demand tickets by pre-registration and a verifiable random draw instead of a race, with single-use access codes for the winners.

## ADDED Requirements

### Requirement: Organiser creates a lottery sale moment
An organiser SHALL be able to create a lottery sale moment for a product of an event on sale (never a rehearsal) with a registration window, the number of tickets to allocate, a maximum per registrant and a purchase window for winners. From creation, the commitment to the draw's random seed (its SHA-256) MUST be shown on the lottery page, and the seed MUST stay secret until the draw. While the lottery is on, its product MUST be sold only with a winner's access code.

#### Scenario: Create a lottery
- **WHEN** the organiser creates a lottery for 1,000 GA passes, maximum 2 per person, with registration open for 7 days
- **THEN** the lottery page shows the window, says registration does not guarantee a ticket, and shows the seed commitment
Test: apps/web/tests/e2e/lottery.spec.ts

#### Scenario: The commitment matches the seed
- **WHEN** a lottery is created
- **THEN** its published commitment is the SHA-256 of its stored seed, and the seed is not shown
Test: services/internal/lottery/register_test.go

#### Scenario: The product is not on normal sale
- **WHEN** someone tries to buy a product a lottery holds without a code
- **THEN** the hold is refused as sold by lottery
Test: services/internal/lottery/register_test.go

### Requirement: One registration per person
A signed-in fan with a verified email SHALL be able to register once per lottery (one per account and one per email), for up to the maximum per registrant and within their cap per person, only during the registration window.

#### Scenario: Register twice
- **WHEN** a fan who has registered tries to register again, or with another account that has the same verified email
- **THEN** the second registration is refused and the first one is shown
Test: services/internal/lottery/register_test.go

#### Scenario: Window closed
- **WHEN** a fan tries to register after the window has closed
- **THEN** the registration is refused
Test: services/internal/lottery/register_test.go

#### Scenario: Within the cap per person
- **WHEN** a fan who may buy only one more ticket for the event registers for two
- **THEN** they are registered for one
Test: services/internal/lottery/register_test.go

### Requirement: Verifiable draw run once
After registration closes, the organiser SHALL run the draw once. Each registration's rank MUST be HMAC-SHA256 keyed by the committed seed over its registration id, ascending, with registrations flagged as likely bots (more than 3 from one client address) ranked after all others; winners are taken in that order until the tickets are allocated. The seed and the ordered list MUST be published so anyone can recompute the result. Running the draw again MUST return the same result.

#### Scenario: Draw allocates winners
- **WHEN** 5,000 fans registered for 1,000 passes and the organiser presses Draw
- **THEN** winners are taken in rank order until 1,000 passes are allocated, and the seed, which matches the commitment, is published with the order
Test: services/internal/lottery/draw_test.go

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
