# waitlist Specification

## Purpose
Lets fans join a waitlist for a sold-out product with a simulated card pre-authorisation, so a returned or resold ticket goes automatically to the next person in line instead of to the fastest clicker.

## Requirements

### Requirement: Join the waitlist with a pre-authorisation
A signed-in fan SHALL be able to join the waitlist of a sold-out product of an event with resale on, once per product, within their cap per person, by pre-authorising the product's current all-in price on a simulated provider for a window they agree to (at most 7 days, never after resale closes). No money MUST be taken at joining, and the fan MUST see their place in line.

#### Scenario: Join a sold-out product's waitlist
- **WHEN** a fan joins the waitlist for a sold-out GA pass and the simulated authorisation succeeds
- **THEN** the fan is on the list with their position, and the authorisation shows as held, not charged
Test: services/internal/waitlist/join_test.go

#### Scenario: Authorisation refused
- **WHEN** the simulated provider refuses the pre-authorisation
- **THEN** the fan is not added and is asked to try another method
Test: services/internal/waitlist/join_test.go

#### Scenario: Product still on sale
- **WHEN** a fan tries to join the waitlist of a product that is not sold out, or a guest tries to join
- **THEN** the product is refused as not sold out, and the guest is asked to sign in
Test: services/internal/waitlist/join_test.go

### Requirement: Resale tickets go to the first person automatically
When a ticket of a product with a non-empty waitlist is listed for resale, the system SHALL hold it for the first person in line who authorised at least its price, capture their pre-authorisation for the listing price and give them the ticket through the normal resale completion. If the capture fails, the system MUST remove that entry with a notice and offer the ticket to the next person.

#### Scenario: A resale listing fills the waitlist
- **WHEN** a holder lists a ticket for a product whose waitlist has 3 fans
- **THEN** the first fan is charged the listing price, the ticket is reissued to them, the seller is paid out, and the listing never appears on the storefront
Test: services/internal/waitlist/allocate_test.go

#### Scenario: Capture fails for the first person
- **WHEN** the first fan's capture fails
- **THEN** that fan is removed with a notice (their place reads failed, capture_failed) and the second fan gets the ticket
Test: services/internal/waitlist/allocate_test.go

#### Scenario: Three listings, three fans
- **WHEN** three tickets of a sold-out product are listed while three fans wait
- **THEN** each fan gets one, in their order, and none reaches the shop
Test: services/internal/waitlist/waitlist_review_test.go

### Requirement: The waitlist takes only what the fan agreed to
While the waitlist has first call, the listing MUST be hidden from the shop and nobody else can buy it. A capture MUST never exceed the amount authorised and MUST never happen after the window the fan agreed to; when nobody waiting can take the ticket, the listing goes on the shop.

#### Scenario: The window the fan agreed to ends
- **WHEN** a fan's window ends before a ticket comes back
- **THEN** their place ends, the authorisation is voided, nothing is ever captured, and a later listing goes on the shop
Test: services/internal/waitlist/allocate_test.go

### Requirement: Leave the waitlist
A fan SHALL be able to leave a waitlist at any time before being allocated; the pre-authorisation MUST be released (simulated void).

#### Scenario: Fan leaves
- **WHEN** a fan leaves the waitlist
- **THEN** they are removed, the authorisation is voided, and everyone behind them moves up one place
Test: services/internal/waitlist/join_test.go

### Requirement: One allocation per listing, and places kept on errors not the fan's own
A listing SHALL be claimed for one waiting fan at a time under its row lock; while a fan is being allocated a listing, no other allocator MUST give it to someone else or put it on the shop. A provider outage, resale switched off or closed, or any other error that is not the fan's own MUST put the fan back in their place; only the fan's cap or a definite decline at capture ends it.

#### Scenario: Two allocators at once
- **WHEN** two allocators run for the same listing while two fans wait
- **THEN** the first fan gets the ticket and the second is still waiting
Test: services/internal/waitlist/waitlist_review_test.go

#### Scenario: The provider is down at capture
- **WHEN** the provider answers unavailable at capture, or resale is switched off while fans wait
- **THEN** the fans keep their places and nothing is captured
Test: services/internal/waitlist/waitlist_review_test.go
