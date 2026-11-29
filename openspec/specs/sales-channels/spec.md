# sales-channels Specification

## Purpose
Lets one event be sold through several shops (presale, VIP, partner or marketplace channels), each with its own products and rules, while all of them draw on the same capacity.

## Requirements

### Requirement: Several shops per event
The system SHALL let an organiser owner or admin add shops to an event, each with a name, an address `/s/<brand>/<locale>/e/<event>/<shop>`, its own subset of the event's visible products and an optional access-code requirement, and SHALL publish them with the event's sale snapshot; the existing `/s/<brand>/...` addresses SHALL keep working unchanged as the main shop.

#### Scenario: VIP shop on the same event
- **WHEN** the organiser adds a VIP shop with only some products and publishes
- **THEN** `/s/<brand>/<locale>/e/<event>/vip` shows only those products with all-in prices and the shop's name, and the main shop is unchanged
- Test: apps/web/tests/e2e/sales-channels.spec.ts

#### Scenario: Shops are sale terms
- **WHEN** shops are added to an event and the brand's shop is published
- **THEN** the sale snapshot carries them with visible products only, and invalid shops (a reserved or duplicate address, an unknown or hidden product, no products) are refused
- Test: apps/web/tests/unit/snapshot-compile.test.ts

#### Scenario: A shop sells only its products
- **WHEN** a hold in the VIP shop asks for a product the shop does not sell, or names a shop the event does not have
- **THEN** the hold is refused and nothing is taken
- Test: services/internal/growth/channels_test.go

### Requirement: Shops share capacity
The system SHALL sell products of every shop from the same capacity pools, so a sale in one shop reduces the stock available in the others and no shop can oversell.

#### Scenario: Pool sold out through the partner shop
- **WHEN** the last tickets of a pool are sold through the partner shop
- **THEN** products of that pool are sold out in every shop of the event
- Test: services/internal/growth/channels_test.go

### Requirement: Access-only shop
The system SHALL refuse to show products or prices, or take holds, in a shop that requires an access code until a valid access code for that shop is applied, using the checkout's code check at hold time; an access-only shop SHALL list no public products, so it sells only the hidden products its access codes unlock and no other shop sells them without a code.

#### Scenario: Partner shop without a code
- **WHEN** a fan opens an access-only partner shop without a code, or holds with a discount code or another shop's access code
- **THEN** the shop asks for the code and the hold is refused
- Test: services/internal/growth/channels_test.go

#### Scenario: Partner shop with its code
- **WHEN** the fan applies the shop's access code
- **THEN** the hidden products the code unlocks appear and can be bought, and the main shop never shows them
- Test: apps/web/tests/e2e/sales-channels.spec.ts

#### Scenario: Access-only shop with public products refused
- **WHEN** the organiser saves an access-only shop that lists a visible product
- **THEN** Studio refuses it (a visible product is sold in the main shop anyway), and the published access shop carries no products of its own
- Test: apps/web/tests/unit/snapshot-compile.test.ts

### Requirement: Channel recorded on orders
The system SHALL record the shop on every order (none for the main shop) and show sales per shop on the sales dashboard.

#### Scenario: Sales split by shop
- **WHEN** orders are paid in the main shop and the VIP shop
- **THEN** the dashboard shows the orders and revenue of each shop separately
- Test: apps/web/tests/e2e/sales-channels.spec.ts
