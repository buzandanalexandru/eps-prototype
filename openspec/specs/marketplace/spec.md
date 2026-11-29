# marketplace Specification

## Purpose
Gives fans one public page where the published events of every organiser on EPS can be discovered, each linking to that organiser's own branded shop.

## Requirements

### Requirement: Public marketplace page
The system SHALL serve a public page at `/marketplace`, in Romanian and English, listing, in pages of at most 30, the published, not yet ended events of every organiser that has switched marketplace listing on (listing is opt-in, off for a new organiser; the sample organisers are listed), with date, venue, organiser brand, the lowest all-in price now and a link to the brand's shop, and SHALL show nothing of drafts, hidden products or organiser amounts.

#### Scenario: Events of two organisers
- **WHEN** two organisers have published events and both are listed
- **THEN** the page shows both organisers' events and each card links to `/s/<brand>/...`
- Test: apps/web/tests/e2e/marketplace.spec.ts

#### Scenario: Unpublished or unlisted events
- **WHEN** an event is only a draft, or its organiser has not switched marketplace listing on or switched it off again
- **THEN** the event does not appear on the page
- Test: apps/web/tests/e2e/marketplace.spec.ts

### Requirement: Sample data labelled
The system SHALL label events of the sample organisers as sample data on the marketplace page.

#### Scenario: Sample NIBIRU events
- **WHEN** a visitor opens the marketplace in Romanian or English
- **THEN** the sample NIBIRU events carry a visible sample data label
- Test: apps/web/tests/e2e/marketplace.spec.ts
