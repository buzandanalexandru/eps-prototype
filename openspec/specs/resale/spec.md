# resale Specification

## Purpose
Lets fans resell a ticket inside the platform at no more than face value, or pass it to a friend for free, with the old code cancelled, a new one issued to the new holder and the seller paid out under the organiser's resale policy.

## Requirements

### Requirement: Organiser sets a resale policy per event
Each event SHALL have a resale policy set by its organiser and published with the sale: resale on or off, an opening time, a closing time (default 2 hours before the event starts) and a published resale fee per ticket. Listing and transfer MUST be possible only while resale is on and open; a rehearsal never offers them.

#### Scenario: Resale switched off
- **WHEN** a holder opens a ticket for an event with resale off
- **THEN** no Sell or Transfer action is shown and the API refuses both
Test: services/internal/resale/policy_test.go

#### Scenario: After the closing time
- **WHEN** a holder tries to list or transfer a ticket after resale has closed
- **THEN** the request is refused with the closing time
Test: services/internal/resale/policy_test.go

#### Scenario: Before the opening time
- **WHEN** a holder tries to list a ticket before resale opens
- **THEN** the request is refused as not open yet
Test: services/internal/resale/policy_test.go

#### Scenario: A rehearsal
- **WHEN** the event is a rehearsal (simulated fans)
- **THEN** resale and transfers are off
Test: services/internal/resale/isolation_test.go

### Requirement: Resale price is capped at face value
A listing's price SHALL be at most the ticket's face value and above the published resale fee: the face value is the all-in amount paid for that ticket, including any upgrade difference and excluding fees for late check-in or upgrades. The cap MUST be enforced by the server.

#### Scenario: Price above face value
- **WHEN** a holder whose ticket cost 300 RON tries to list it for 320 RON through the API
- **THEN** the listing is refused with the maximum of 300 RON
Test: services/internal/resale/listing_test.go

#### Scenario: Early-bird ticket after a price rise
- **WHEN** a ticket bought at 200 RON is listed after the product's price rose to 350 RON
- **THEN** the maximum price is 200 RON
Test: services/internal/resale/listing_test.go

#### Scenario: Seller sees the payout before listing
- **WHEN** a holder enters a price of 280 RON with a resale fee of 15 RON
- **THEN** the form shows the buyer pays 280 RON and the seller receives 265 RON
Test: apps/web/tests/e2e/resale.spec.ts

### Requirement: Which tickets can be listed or transferred
A ticket SHALL be listed or transferred only if it is valid, held by the requester's account, fully paid, not already admitted at the door, not suspended, not already listed, not in a pending transfer or upgrade, and not a squad seat its leader covered that a friend may still claim. A guest holder is asked to sign in.

#### Scenario: Ticket on an unfinished instalment plan
- **WHEN** a holder with 3 of 10 instalments paid tries to list the ticket
- **THEN** the listing is refused with "Finish your instalments to resell this ticket"
Test: services/internal/resale/listing_test.go

#### Scenario: Ticket already scanned at the door
- **WHEN** an entry for a listed ticket that was scanned before it was listed (an offline door) reaches the server
- **THEN** the entry counts, the listing closes and is no longer offered, and a buyer holding it is refunded at payment
Test: services/internal/resale/listing_test.go

#### Scenario: A squad seat a friend may still claim
- **WHEN** a squad leader tries to list, transfer or upgrade the ticket of a seat they covered and nobody has claimed yet
- **THEN** it is refused
Test: services/internal/resale/isolation_test.go

#### Scenario: Someone else's ticket
- **WHEN** another account, or a guest, tries to list a ticket
- **THEN** another account gets "not found" and a guest is asked to sign in
Test: services/internal/resale/listing_test.go

### Requirement: A listed ticket is paused until it is sold or delisted
A listed ticket SHALL stay its seller's but MUST NOT be usable at the same time as it is sold: while listed it shows no code, the door refuses it ("Listed for resale") and it cannot be listed again, transferred or upgraded. The seller MUST be able to delist it while no buyer holds it, which makes it valid again.

#### Scenario: Delist before anyone buys
- **WHEN** the seller delists a listed ticket that no buyer holds
- **THEN** the listing is withdrawn and the ticket is valid for the seller again, with its codes
Test: services/internal/resale/listing_test.go

#### Scenario: Delist while a buyer holds it
- **WHEN** the seller delists while a buyer's hold on the listing is active
- **THEN** the delist is refused until the hold ends
Test: services/internal/resale/listing_test.go

#### Scenario: A listed ticket at the door
- **WHEN** a door scans a listed ticket
- **THEN** it is refused, and the ticket shows no code to its seller
Test: services/internal/resale/listing_test.go

### Requirement: Buying a resale ticket reissues it
A signed-in buyer SHALL buy a listed ticket through the normal checkout at the listing price, all-in, with its face value shown; the ticket counts against the buyer's cap per person. When the payment is confirmed, the ticket MUST be reissued to the buyer with a new code and cleared personalisation, and the old code MUST be revoked, in one transaction.

#### Scenario: Resale sale completes
- **WHEN** a buyer's payment for a listed ticket is confirmed
- **THEN** the ticket has a new generation held by the buyer, the buyer is asked to name it, the seller's wallet and ticket page show it as sold, and the revocation feed lists the old generation
Test: services/internal/resale/sale_test.go

#### Scenario: Old code at the door
- **WHEN** a door device that has synced since the sale scans the seller's old code
- **THEN** it shows "This ticket was transferred or replaced", and the buyer's new code is accepted
Test: apps/web/tests/e2e/resale.spec.ts

#### Scenario: Payment for a resale ticket fails
- **WHEN** the buyer's payment is declined or the hold expires
- **THEN** the listing returns to listed and the ticket stays with the seller unchanged
Test: services/internal/resale/sale_test.go

#### Scenario: Two buyers pick the same listing
- **WHEN** two buyers try to hold the same listing at once
- **THEN** one gets the hold and the other is told it is no longer available
Test: services/internal/resale/sale_test.go

#### Scenario: A late payment after the listing went to someone else
- **WHEN** a buyer's payment succeeds after their hold ended and another buyer holds the listing
- **THEN** that payment is refunded and the ticket does not move
Test: services/internal/resale/sale_test.go

#### Scenario: Buyer at their cap
- **WHEN** a buyer who already has the most tickets one person may buy for the event tries to hold a resale ticket
- **THEN** the hold is refused with the cap
Test: services/internal/resale/sale_test.go

### Requirement: Seller is paid out to the EPS Wallet
On a resale sale the seller SHALL be credited the listing price minus the published resale fee to their EPS Wallet (simulated payout), recorded in the ledger in the same transaction as the reissue; the ledger MUST balance.

#### Scenario: Payout recorded
- **WHEN** a ticket listed at 280 RON with a 15 RON fee is sold
- **THEN** the ledger shows 280 RON in from the buyer, 265 RON credited to the seller's wallet and 15 RON to the fee account, and the entries sum to zero
Test: services/internal/resale/payout_test.go

#### Scenario: Reissue fails after payment
- **WHEN** the ticket can no longer change hands when the buyer's payment is confirmed
- **THEN** no payout is posted, the payment is refunded (simulated), and the ticket stays with the seller
Test: services/internal/resale/payout_test.go

### Requirement: Transfer a ticket to a friend
The holder SHALL be able to send a ticket for free to a friend by link. The transfer MUST stay pending until the friend accepts, signed in, and the sender MUST be able to cancel it until then. On acceptance the ticket MUST be reissued to the friend with a new code and cleared personalisation.

#### Scenario: Friend accepts
- **WHEN** the friend opens the transfer link and accepts, signed in (a guest is asked to sign in first)
- **THEN** the ticket is reissued to the friend, leaves the sender's wallet, and the sender's old code is revoked
Test: services/internal/resale/transfer_test.go

#### Scenario: Sender cancels
- **WHEN** the sender cancels a pending transfer
- **THEN** the link stops working and the ticket stays with the sender unchanged
Test: services/internal/resale/transfer_test.go

#### Scenario: Transfer link opened twice
- **WHEN** a transfer link that was already accepted is opened again
- **THEN** the page says the ticket has already been accepted
Test: services/internal/resale/transfer_test.go

### Requirement: Transfer links are private
A transfer link's token MUST be unguessable (128 bits, stored only as its hash), MUST expire when resale closes or after 7 days, and MAY be made for one email address only. The link MUST show the event and product only, never the sender or anyone's personal data.

#### Scenario: A transfer for one email address
- **WHEN** an account with another email opens a transfer made for a friend's email
- **THEN** it cannot accept it; the friend's account with that verified email can
Test: services/internal/resale/transfer_test.go

#### Scenario: Guessing links
- **WHEN** a client, signed in or not, tries more than 20 unknown transfer tokens in a minute
- **THEN** further attempts are refused for a while, and refused too when the counter cannot be read
Test: services/internal/resale/transfer_test.go, services/internal/resale/resale_review_test.go

### Requirement: Resale tickets on the storefront
The storefront SHALL show, for each product with listings on offer, the resale tickets with their price and face value, labelled as official face-value resale, in Romanian and English; a sold-out product says when there are none.

#### Scenario: Sold-out product with listings
- **WHEN** a fan opens a sold-out product that has 3 listings
- **THEN** a resale section shows the 3 tickets with "Face value" next to each price
Test: services/internal/resale/resale_review_test.go, apps/web/tests/e2e/resale.spec.ts

### Requirement: Resale data stays with its organiser and its person
Listings, transfers, waitlist places and lottery registrations SHALL be organiser data that another organiser can never read. Erasing a person MUST remove their id from their listings, transfers, waitlist places and registrations without touching other people's tickets.

#### Scenario: Another organiser
- **WHEN** another organiser's scope reads the resale tables
- **THEN** it sees none of this organiser's rows
Test: services/internal/resale/isolation_test.go

#### Scenario: Erasure of a seller after a sale
- **WHEN** a seller whose ticket was resold asks for their data to be erased
- **THEN** the listing keeps its amounts and payout entry without the seller's id, and the buyer's ticket is unchanged
Test: services/internal/resale/isolation_test.go

### Requirement: Listings close when resale closes
When resale closes or is switched off, a listing MUST no longer be shown, bought or paid for: a payment that arrives after the close MUST be refunded with the ticket left with its seller, and the worker MUST withdraw the event's open listings (reason resale_closed) and make each ticket usable again for its seller, unless a buyer's live order still holds it.

#### Scenario: Resale closes with a ticket listed
- **WHEN** resale closes while a ticket is listed and a buyer's hold on it is paid after the close
- **THEN** the payment is refunded, the listing is withdrawn as resale_closed and the ticket is valid again for its seller with a lifted row for the door
Test: services/internal/resale/resale_review_test.go

### Requirement: Resale orders are paid in one payment
A resale order SHALL be paid in full in one payment: no instalment plan is offered or accepted, and a payment that does not cover the listing price MUST be refunded without moving the ticket.

#### Scenario: An instalment deposit for a resale order
- **WHEN** a resale order's payment is an instalment deposit or less than the price
- **THEN** it is refunded and the ticket stays with its seller
Test: services/internal/resale/resale_review_test.go

### Requirement: Transfers are bounded
Accepting a transfer MUST respect the recipient's cap per person (a recipient already at it is refused), and one ticket MAY be transferred at most 3 times.

#### Scenario: A fourth transfer
- **WHEN** the holder of a ticket already transferred 3 times tries to transfer it again
- **THEN** the transfer is refused
Test: services/internal/resale/resale_review_test.go
