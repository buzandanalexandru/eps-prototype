# upgrades Specification

## Purpose
Lets a fan move a ticket to a better product the organiser offers as an upgrade, such as GA to VIP, paying the difference plus a published fee, with the ticket reissued as the new product.

## Requirements

### Requirement: Organiser defines upgrade paths
An organiser SHALL be able to define upgrade paths between products of the same event, each with an upgrade fee, published with the sale. A ticket MUST show an Upgrade action only for paths whose target product has stock and only to its account holder.

#### Scenario: VIP has stock
- **WHEN** a GA ticket holder opens their ticket and a GA-to-VIP path exists with VIP stock left
- **THEN** an Upgrade to VIP action shows the all-in price to pay
Test: services/internal/upgrade/upgrade_test.go

### Requirement: Pay the difference and reissue the ticket
The upgrade price SHALL be the target's current all-in price minus the ticket's face value (never below zero) plus the upgrade fee, paid through the simulated payment flow on the normal checkout. When payment is confirmed, the ticket MUST be reissued as the target product with a new code and the same name, its face value MUST rise by the difference, and one unit of the original product MUST return to its stock.

#### Scenario: GA to VIP
- **WHEN** a holder of a 300 RON GA ticket upgrades to VIP at 550 RON with a 20 RON fee and the payment is confirmed
- **THEN** they pay 270 RON, the ticket becomes VIP at a new generation with its name kept, its face value becomes 550 RON, VIP stock drops by one and GA stock rises by one
Test: services/internal/upgrade/upgrade_test.go

#### Scenario: The upgrade on the live ticket
- **WHEN** a holder presses Upgrade on their ticket and pays on the checkout
- **THEN** the ticket shows the new product with its name and a live code
Test: apps/web/tests/e2e/resale.spec.ts

#### Scenario: VIP sells out during the upgrade
- **WHEN** the last VIP unit is taken by someone else before the holder's upgrade hold is placed
- **THEN** the upgrade is refused before any charge and the ticket stays GA
Test: services/internal/upgrade/upgrade_test.go

#### Scenario: Ticket cannot be upgraded
- **WHEN** a ticket is on an unfinished instalment plan, listed for resale, suspended or already admitted
- **THEN** no Upgrade action is shown and the API refuses the upgrade
Test: services/internal/upgrade/upgrade_test.go

### Requirement: Upgrades follow the sale's gates
An upgrade MUST NOT be offered or started into a product a lottery holds, outside the target's sales window, or after upgrades close (when resale closes, else 2 hours before the start), and MUST be paid in one payment. A chained upgrade MUST give back the unit the ticket held last, and each unit's return MUST be recorded in the paid transaction and retried until done.

#### Scenario: An upgrade into a lottery product
- **WHEN** a GA holder tries to upgrade to a product an open lottery holds
- **THEN** no Upgrade action is shown and the API refuses it
Test: services/internal/upgrade/upgrade_review_test.go

#### Scenario: GA to VIP and back
- **WHEN** a ticket is upgraded GA to VIP and then VIP to GA
- **THEN** the VIP unit is given back from the first upgrade order, and both returns are recorded as done
Test: services/internal/upgrade/upgrade_review_test.go
