# payouts Specification

## Purpose
Shows each organiser how it gets paid: a choice between connecting its own merchant account and letting EPS act as merchant, and a simulated list of payouts, without any real money or bank details.

## Requirements

### Requirement: Payment account choice
The system SHALL let the organiser owner choose between connecting its own merchant account and letting the platform act as merchant, through a simulated connect flow that collects no bank or card details, SHALL show the account's status with a notice that no real payments are made, and SHALL keep every switch in a history so payouts of earlier weeks keep the account they went to.

#### Scenario: Connect a merchant account
- **WHEN** the owner chooses "Connect your own merchant account" and completes the simulated connect flow
- **THEN** the screen shows the account as connected (simulated) and a notice that no real payments are made, and the flow asked for nothing
- Test: apps/web/tests/e2e/payouts.spec.ts

#### Scenario: Not the owner
- **WHEN** a box office member opens the payment account screen
- **THEN** the screen is read-only and the choice cannot be changed
- Test: apps/web/tests/e2e/payouts.spec.ts

### Requirement: Simulated payouts list
The system SHALL list weekly payouts (Monday to Sunday, Bucharest) computed from the organiser's paid net revenue (sales, upgrades and resale fees, less refunds, never rehearsals), each with period, amount and a status of scheduled or paid (simulated).

#### Scenario: Payouts after sales
- **WHEN** the organiser has real and simulated paid orders
- **THEN** the payouts list holds the real orders' net only
- Test: services/internal/growth/rollup_test.go
