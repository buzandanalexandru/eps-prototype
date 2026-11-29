# audience Specification

## Purpose
Makes each organiser the owner of its buyer list: a table of its buyers with their consents and an export the organiser can take to its own tools.

## Requirements

### Requirement: Consent recorded with time and wording
The system SHALL record, for every consent a checkout asks, whether it was given, the wording shown (both languages) and the time, and SHALL let the organiser mark a consent question as marketing consent.

#### Scenario: Marketing consent at checkout
- **WHEN** a fan ticks the organiser's marketing consent and pays
- **THEN** the organiser's Audience shows the buyer as consenting with the consent's wording
- Test: apps/web/tests/e2e/audience.spec.ts

#### Scenario: A fan withdraws marketing consent
- **WHEN** a signed-in fan withdraws their marketing consent on their account page
- **THEN** their consent is recorded as withdrawn with its time, and no organiser's default export holds them any more; a marketing consent can never be a required question
- Test: services/internal/growth/audience_test.go

### Requirement: Buyers table with consent flags
The system SHALL show the organiser owner or admin a table of the people who paid for its orders (account and guest buyers), with email, name, number of orders, total spent and their last recorded marketing consent, and nobody else's buyers.

#### Scenario: Buyers of one organiser
- **WHEN** a fan buys from two different organisers and the first organiser opens its Audience
- **THEN** the fan appears with only the orders and consents from the first organiser
- Test: services/internal/growth/audience_test.go

### Requirement: CSV export respects consent
The system SHALL export the buyers table as CSV in audited parts of at most 2,000 buyers, containing only buyers with marketing consent by default; an export of all buyers SHALL be available to owners only; every part SHALL be recorded with who exported it, when and which scope; cells SHALL be escaped so a spreadsheet never runs them as formulas.

#### Scenario: Default export
- **WHEN** an admin exports the audience of an organiser with 3 consenting and 2 non-consenting buyers
- **THEN** the export has the 3 consenting buyers, an admin's export of all buyers is refused, and the owner's is recorded in the export log
- Test: services/internal/growth/audience_test.go

#### Scenario: Export file
- **WHEN** an organiser with one consenting and one non-consenting buyer downloads the default export
- **THEN** the CSV has a header row with the consent columns and the consenting buyer only, and the export log lists the part
- Test: apps/web/tests/e2e/audience.spec.ts

#### Scenario: Spreadsheet formula in a name
- **WHEN** a buyer's name starts with `=`, `+`, `-` or `@`
- **THEN** the exported cell is prefixed so a spreadsheet does not run it as a formula
- Test: apps/web/tests/unit/audience-export.test.ts

### Requirement: Deleted people are not exported
The system SHALL exclude buyers who deleted their personal data from the table and from every later export.

#### Scenario: Buyer deleted their account
- **WHEN** a buyer erases their personal data and the organiser exports again
- **THEN** that buyer is not in the table or the export
- Test: services/internal/growth/audience_test.go
