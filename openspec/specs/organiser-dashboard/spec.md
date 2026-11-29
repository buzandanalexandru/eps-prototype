# organiser-dashboard Specification

## Purpose
Gives each organiser a live, reconciled view of its sales (orders, revenue, fees and net per event, product, day and shop), so it can run an on-sale and its business from EPS Studio.

## Requirements

### Requirement: Sales summary per event
The system SHALL show, for each event of the signed-in organiser, the number of paid orders, tickets sold, gross revenue (all-in amounts paid, after code discounts), platform fees and net revenue, per product, per day and per shop, in the event's currency, with totals equal to the sum of each breakdown's rows.

#### Scenario: Totals by product and day
- **WHEN** an organiser opens the Sales screen of an event with paid orders on two days for two products
- **THEN** the screen shows orders, tickets, gross, fees and net for each product and for each day, and the totals equal the sum of the rows
- Test: services/internal/growth/rollup_test.go

#### Scenario: Sales screen in the browser
- **WHEN** an organiser opens the Sales screen of an event with a paid order of two tickets
- **THEN** the totals show one order and two tickets, and the product and day rows show the same gross, on desktop and on a phone in Romanian without horizontal scroll
- Test: apps/web/tests/e2e/sales-dashboard.spec.ts

#### Scenario: Only paid orders count
- **WHEN** an event has orders that are held, expired, declined and paid
- **THEN** only paid orders count toward orders, tickets and revenue, and the other states are shown as separate counts
- Test: services/internal/growth/rollup_test.go

### Requirement: Order kinds and refunds are counted by a stated rule
The system SHALL count new-ticket sales (kind sale) in the totals and in every breakdown, count upgrades as their own line with their price and no new tickets, count resale as the secondary market's own line (the buyers' payments as volume, the organiser's published resale fee as its net, no new tickets), and SHALL take an order out of every figure once it is refunded or its instalment plan is cancelled.

#### Scenario: Upgrades and resale are their own lines
- **WHEN** an event has two new-ticket sales, an upgrade of one ticket and a face-value resale of the other
- **THEN** Sales holds the two new tickets only, the upgrade line holds its price with no ticket, the resale line holds the buyers' payment as volume and the organiser's resale fee as net with no ticket, and the payouts hold all three nets
- Test: services/internal/growth/kinds_test.go

#### Scenario: Refund after the sale was counted
- **WHEN** a counted paid order is refunded
- **THEN** the order leaves the totals and every breakdown
- Test: services/internal/growth/rollup_test.go

### Requirement: Figures reconcile with orders
The system SHALL compute fees from the amounts recorded on each order at sale time, keep amounts in minor units without mixing currencies, and produce totals that equal the sum of the underlying paid orders exactly, however often an order's events are delivered.

#### Scenario: Fee policy changed after sales
- **WHEN** the organiser changes its fee policy from pass-on to absorb after orders were paid
- **THEN** the fees of those orders keep the values recorded at sale time and only later orders use the new policy
- Test: services/internal/growth/rollup_test.go

#### Scenario: Reconciliation after redelivered events
- **WHEN** the same `order.paid` event is delivered to the roll-up several times, including by two consumers at once after a claimed retry
- **THEN** the dashboard counts the order once and its totals equal a direct sum over the paid orders
- Test: services/internal/growth/rollup_test.go

#### Scenario: Backfill and rebuild
- **WHEN** paid orders exist that the roll-up has not seen (a cold start) or an organiser's roll-up is rebuilt
- **THEN** the figures are recomputed from the orders and equal them exactly
- Test: services/internal/growth/rollup_test.go

### Requirement: Live updates during an on-sale
The system SHALL update the Sales screen of an event while it is open, within 3 seconds of an order being paid, at most once per second, without a page reload.

#### Scenario: A sale appears live
- **WHEN** an order is paid while the organiser has the Sales screen open
- **THEN** the orders and tickets figures rise without a reload
- Test: apps/web/tests/e2e/sales-dashboard.spec.ts

### Requirement: Day buckets in the organiser's time zone
The system SHALL group sales by calendar day in the Europe/Bucharest time zone.

#### Scenario: Order just after midnight
- **WHEN** an order is paid at 23:30 UTC on 1 July (02:30 on 2 July in Bucharest)
- **THEN** it is counted on 2 July
- Test: services/internal/growth/rollup_test.go

### Requirement: Simulated and sample sales labelled
The system SHALL count orders created by the on-sale simulator (rehearsal orders) only when the Simulated filter is on, then label the figures and show the simulated subtotal; the sample organiser's figures SHALL carry the sample data label.

#### Scenario: Filter simulated orders
- **WHEN** an event has both simulated and real orders and the Simulated filter is off
- **THEN** the figures include only the real orders, and with the filter on they include both with the simulated subtotal
- Test: services/internal/growth/rollup_test.go

#### Scenario: Simulated label on the screen
- **WHEN** the organiser switches the Simulated filter on
- **THEN** the screen shows the simulated label
- Test: apps/web/tests/e2e/sales-dashboard.spec.ts

### Requirement: Dashboard kept per organiser
The system SHALL show only the signed-in organiser's events and orders.

#### Scenario: Another organiser's event
- **WHEN** an organiser requests the sales summary of an event that belongs to another organiser
- **THEN** the system answers not found and returns no figures
- Test: services/internal/growth/rollup_test.go
