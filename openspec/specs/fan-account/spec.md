# fan-account Specification

## Purpose
Gives a signed-in fan one place to see their orders, their tickets and their instalment schedules, including orders bought as a guest and claimed later.

## Requirements

### Requirement: Orders list
The fan account SHALL list the fan's orders, newest first, each with its organiser, event, order number, all-in total and its current state as recorded by the system (held, paying, paid, tickets issued, declined, expired).

#### Scenario: Orders with different states
- **WHEN** a fan with one paid order and one expired order opens the account
- **THEN** both appear with their true states and totals, and the issued one links to its tickets
Test: manual check on the deployed preview (account page lists an issued and an expired order)

#### Scenario: Claimed guest order
- **WHEN** a fan claims an order bought as a guest
- **THEN** that order and its tickets appear in the account and the trip wallet
Test: apps/web/tests/e2e/fan-account.spec.ts

### Requirement: Tickets list
The fan account SHALL list the tickets the fan currently holds with their product, event and state (valid, needs a name, checked in, suspended), each linking to the live ticket. A ticket the fan no longer holds (transferred or claimed by someone else) is not listed.

#### Scenario: Open a ticket from the account
- **WHEN** the fan presses a ticket in the list
- **THEN** its live ticket page with the rotating code opens
Test: manual check on the deployed preview (open a ticket from the account)

### Requirement: Instalment schedules
The fan account SHALL show each instalment plan with its payments, due dates and statuses (scheduled, paid, overdue, grace period), and a "Pay now" action for the next or overdue payment that charges the plan's saved card through the simulated payment flow.

#### Scenario: Pay the next instalment
- **WHEN** the fan presses Pay now on a scheduled instalment and the simulated payment succeeds
- **THEN** that payment shows as paid and the paid count increases by one
Test: apps/web/tests/e2e/fan-account.spec.ts

#### Scenario: Overdue plan
- **WHEN** a plan has an overdue payment
- **THEN** the plan is marked overdue with the amount due, and the account links to the suspended ticket
Test: manual check on the deployed preview (a plan whose next payment the provider declines shows as overdue, linking to its suspended ticket)

### Requirement: Delete my personal data
A signed-in fan SHALL be able to delete their account and personal data in every organiser's sales data (GDPR): afterwards nothing on their orders (guest and rehearsal orders included), tickets, wallets, saved cards, payments, caps or waiting-room rows names them. Money records the law requires MUST stay, anonymised. Held tickets MUST be revoked at the door. It MUST be refused while an order is in progress (paid but not yet issued counts) and for an organiser's team member.

#### Scenario: Delete my data
- **WHEN** a fan with paid orders at two organisers, a guest order placed with their email, a rehearsal order, a wallet and waiting-room rows deletes their data
- **THEN** no order, ticket, wallet, saved card, payment attempt or waiting-room row names them any more, the amounts and the ledger are unchanged, and their tickets are cancelled with the door told
Test: services/internal/tickets/erase_test.go

#### Scenario: Order in progress
- **WHEN** the fan holds tickets in an unpaid order and asks to delete their data
- **THEN** nothing is changed and the fan is asked to finish or cancel the order first
Test: services/internal/tickets/erase_test.go

#### Scenario: Account removed
- **WHEN** the fan confirms "Delete my data" on the account page
- **THEN** they are signed out, their account no longer exists and their old ticket is not found for anyone
Test: apps/web/tests/e2e/fan-account.spec.ts

### Requirement: Erasure is scoped to the requester
Erasure SHALL touch only the requester's data: only tickets the person holds are cancelled and anonymised; where the person is only the previous holder of a ticket, that reference is removed and the current holder is left alone; a guest id found by the person's email touches only the person's own orders. The person's orders MUST be locked while erasing, and the door feed MUST NOT keep the person's name.

#### Scenario: A ticket the person passed on
- **WHEN** a fan whose ticket was claimed by another account deletes their data
- **THEN** the new holder's ticket, name and codes are unchanged and nothing on it names the fan
Test: services/internal/tickets/erase_scope_test.go

#### Scenario: A guest id shared with someone else's order
- **WHEN** the fan's email also matches a guest id used by another person's order
- **THEN** only the fan's own orders and tickets are anonymised
Test: services/internal/tickets/erase_scope_test.go

#### Scenario: No name left in the door feed
- **WHEN** a fan with a named ticket deletes their data
- **THEN** no door feed row and no door sync answer carries their name
Test: services/internal/tickets/erase_scope_test.go

#### Scenario: Erasure racing an issue
- **WHEN** a fan asks to delete their data while one of their orders is paid and its tickets are being issued
- **THEN** the erasure waits for the order's lock and is refused as in progress, or runs after the tickets exist and cancels them
Test: services/internal/tickets/erase_scope_test.go
