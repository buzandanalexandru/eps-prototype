# webhooks Specification

## Purpose
Sends the organiser's own systems a signed notice of what happens on EPS (orders paid, tickets issued and more), with retries and a delivery log, so organisers can connect EPS to their CRM, accounting or access tools.

## Requirements

### Requirement: Webhook endpoints
The system SHALL let an owner or admin add up to 10 HTTPS webhook endpoints with a chosen list of event types (`order.paid`, `order.issued`, `order.expired`, `order.refunded`, `order.cancelled`), SHALL show the endpoint's signing secret once at creation or rotation and store it only encrypted, and SHALL let a rotated endpoint's previous secret also sign for 24 hours.

#### Scenario: Add an endpoint
- **WHEN** an admin adds an HTTPS endpoint subscribed to `order.paid`
- **THEN** the endpoint is listed as active and its secret is shown once and never again
- Test: apps/web/tests/e2e/webhooks.spec.ts

#### Scenario: Private address refused
- **WHEN** an admin enters an `http://` URL, a port other than 443 or 8443, or a URL that is, or resolves to, a private, loopback, link-local (such as the cloud metadata address), carrier-grade NAT or reserved address, an IPv6 address outside global unicast, or the platform's own ingress address
- **THEN** the endpoint is refused with a message, and the same check runs again before every delivery, after DNS resolution, connecting only to the checked address and never following a redirect
- Test: services/internal/webhooks/target_test.go

#### Scenario: Rotated secret
- **WHEN** an admin rotates an endpoint's secret
- **THEN** deliveries carry signatures with both the new and the previous secret for 24 hours, and a second rotation within those 24 hours is refused
- Test: services/internal/webhooks/deliver_test.go

### Requirement: Signed deliveries
The system SHALL deliver each subscribed event at least once as a JSON POST carrying an event id (the same on every attempt), a timestamp and an HMAC-SHA256 signature of the timestamp and body made with the endpoint's secret, only for events of the endpoint's own organiser, without personal data and never for simulated orders.

#### Scenario: Receiver verifies the signature
- **WHEN** an order of the organiser is paid, and the event reaches the worker several times
- **THEN** the endpoint receives one POST whose signature verifies with its secret (and fails for another body or secret, or an old timestamp), and another organiser's endpoints receive nothing
- Test: services/internal/webhooks/deliver_test.go

### Requirement: Retries and failure
The system SHALL treat any 2xx answer within 5 seconds as delivered and SHALL otherwise retry with growing delays up to 6 attempts in total, then mark the delivery failed; redeliveries SHALL keep the same event id; after 20 failed attempts in a row the endpoint SHALL be turned off and flagged.

#### Scenario: Receiver down, then back
- **WHEN** the endpoint answers 500 twice and then 200
- **THEN** the delivery log shows three attempts with their status codes and the delivery ends as delivered with one event id
- Test: services/internal/webhooks/deliver_test.go

#### Scenario: Receiver keeps failing
- **WHEN** the endpoint keeps answering 500
- **THEN** each delivery fails after 6 attempts and the endpoint is turned off after 20 failed attempts in a row
- Test: services/internal/webhooks/deliver_test.go

#### Scenario: Slow receiver
- **WHEN** the endpoint takes longer than 5 seconds to answer
- **THEN** the attempt ends as timed out and is retried later
- Test: services/internal/webhooks/deliver_test.go

#### Scenario: One organiser's backlog does not starve the others
- **WHEN** one organiser has thousands of due deliveries, or a disabled endpoint with a large backlog, and another organiser has one due delivery
- **THEN** the other organiser's delivery is sent within the next claim, a disabled endpoint's deliveries are parked and claim nothing, and an endpoint's pending deliveries never exceed 5,000
- Test: services/internal/webhooks/webhooks_starve_test.go

### Requirement: Delivery log and test event
The system SHALL show per endpoint a bounded log of deliveries (event type, time, attempts, last status) with a Redeliver action and a Send test event action, and SHALL offer sample organisers a built-in demo receiver that verifies signatures.

#### Scenario: Send a test event
- **WHEN** an admin of the sample organiser presses Send test event on an endpoint pointed at the built-in demo receiver
- **THEN** a `test.ping` delivery appears in the log as delivered and the demo receiver shows a verified signature; test events are limited to 5 a minute per endpoint and redeliveries to one per 10 seconds per delivery, and the demo receiver keeps verified receipts only
- Test: apps/web/tests/e2e/webhooks.spec.ts
