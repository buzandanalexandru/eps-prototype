# squad-buy Specification

## Purpose
Lets one fan hold tickets for a whole group while each friend pays their own share, or first instalment, from a personal link, with unpaid shares released at the deadline or covered by the leader, and each friend holding and naming their own ticket.

## Requirements

### Requirement: Organiser controls squad buy per event
Squad buy SHALL be available on an event only when the organiser has switched it on for that event, with a squad window the organiser sets (10 minutes to 48 hours, default 30 minutes). Both values MUST be part of the published sale snapshot, so a live sale keeps the published values until the next publish. Events created from this step on start with squad buy on; events that existed before start with it off. A rehearsal never offers squad buy.

#### Scenario: Squad buy switched off
- **WHEN** a fan views a product on an event with squad buy off
- **THEN** no "Buy as a squad" option is shown and the squad API refuses to create a squad for that event
Test: services/internal/squad/create_test.go, apps/web/tests/unit/ticket-picker.test.ts

#### Scenario: Window comes from the snapshot
- **WHEN** the organiser changes the squad window in Studio after publishing
- **THEN** squads started on the live sale keep the published window until the next publish
Test: services/internal/squad/create_test.go, apps/web/tests/unit/snapshot-compile.test.ts

#### Scenario: Organiser switches squad buy in Studio
- **WHEN** the organiser unticks squad buy or enters a window outside 10 to 2,880 minutes on the event's page, then publishes
- **THEN** a window out of range is refused with its reason, a saved switch and window are shown on the event's page, and the shop offers squad buy (with the window) only after a publish with it on
Test: apps/web/tests/e2e/squad-buy.spec.ts

### Requirement: Leader takes one group hold
A fan who may check out SHALL be able to start a squad of N tickets of one ticket product (one day or slot), where N is at least 2, at most 10, at most the product's and the sale's maximum per order and at most the leader's remaining cap. Creating the squad MUST hold all N units or none, MUST require a valid queue pass when the sale uses the waiting room, and MUST give the leader their own seat order to pay first. A simulated fan can never start a squad.

#### Scenario: Squad of four
- **WHEN** an admitted fan starts a squad of 4 GA passes
- **THEN** 4 units are held together, the squad is forming with 4 seats, seat 1 is the leader's own order, the leader sees a link for each of the other seats, and the stock left drops by 4
Test: services/internal/squad/create_test.go

#### Scenario: Not enough stock
- **WHEN** a fan starts a squad of 4 and only 3 units are left
- **THEN** no units are held and the fan is told only 3 are left, with the option to start a squad of 3
Test: services/internal/squad/create_test.go

#### Scenario: Over the leader's cap
- **WHEN** a fan with a cap of 4 who already bought 2 tickets starts a squad of 4
- **THEN** the squad is refused with the number they can still buy
Test: services/internal/squad/create_test.go

#### Scenario: No queue pass
- **WHEN** a fan without a valid queue pass starts a squad on a sale with the waiting room on
- **THEN** the request is refused like any checkout without a pass, and nothing is held
Test: services/internal/squad/create_test.go

#### Scenario: Double click on Start
- **WHEN** the leader's Start is sent twice with the same idempotency key
- **THEN** one squad is created and one set of units held
Test: services/internal/squad/create_test.go

#### Scenario: Simulated fan
- **WHEN** a simulator token tries to start a squad, or the event is a rehearsal
- **THEN** it is refused as outside its rehearsal checkout, and a rehearsal offers no squad buy
Test: services/internal/squad/create_test.go

### Requirement: One live squad per leader, short while a queue runs
A leader SHALL lead at most one live squad per sale moment (or per event without sale moments). While the sale uses the waiting room, a squad's window MUST be at most 60 minutes.

#### Scenario: A second live squad
- **WHEN** a leader whose squad is still open starts another one for the same sale
- **THEN** it is refused, naming the squad they already lead
Test: services/internal/squad/review_rules_test.go

#### Scenario: Window with a waiting room
- **WHEN** a squad starts on a sale with the waiting room on and an event window of 10 hours
- **THEN** the squad holds its seats for 60 minutes
Test: services/internal/squad/review_rules_test.go

### Requirement: A squad is one admitted order split among payers
A squad SHALL take the waiting room's capacity of one admitted fan: the leader's pass admits the whole group hold and is used when the leader's own seat is paid, and friends paying a seat MUST NOT need a pass (they take no new stock). Every seat MUST count against the leader's cap per person until someone else pays it or it is released, and each friend's own cap MUST be checked when they take a seat and again at payment.

#### Scenario: Squad and solo purchases share the cap
- **WHEN** a leader with a cap of 4 who bought 2 tickets leads a squad of 2 whose friend has not paid yet
- **THEN** a further solo ticket for the leader is refused at the cap
Test: services/internal/squad/create_test.go

### Requirement: A seat counts once
A seat the leader takes over to cover SHALL never count twice against the leader, a cover the leader abandons MUST keep counting the seat once, a seat released before activation MUST stop counting, and a squad ticket a friend claimed MUST count for the friend, not the leader.

#### Scenario: Covering at the cap
- **WHEN** a leader whose squad fills their cap covers one of its seats, or covers one and then abandons the cover
- **THEN** the cover is allowed (the seat already counts), and an abandoned cover leaves the seat counted once, so no further ticket is allowed
Test: services/internal/squad/review_cap_test.go

#### Scenario: Seat released while forming
- **WHEN** the leader releases a seat before paying their share, then pays
- **THEN** the released seat no longer counts against the leader
Test: services/internal/squad/review_activation_entries_test.go

### Requirement: Friends face the same defences
When the sale uses bot defence, a friend with a place in its waiting room SHALL be scored like a solo buyer and asked for the one-time code when risky. Taking, leaving and covering seats MUST be rate-limited per client and per seat.

#### Scenario: A seat changing hands too often
- **WHEN** one seat is taken and given back more than 8 times in 10 minutes
- **THEN** the next take is refused until later
Test: services/internal/squad/review_rules_test.go

### Requirement: Squad starts when the leader pays their share
A new squad SHALL stay forming with the normal checkout hold time until the leader's own share is paid; then it MUST become active and its seats MUST be held until the squad deadline (now plus the window). A forming squad whose leader's order ends without payment MUST expire with all its units released. Friends cannot take a seat while the squad is forming.

#### Scenario: Leader pays first share
- **WHEN** the leader's payment for seat 1 is confirmed
- **THEN** the squad becomes active, its deadline is now plus the squad window, the other seats hold until that deadline, and the leader's ticket is issued
Test: services/internal/squad/lifecycle_test.go

#### Scenario: Leader never pays
- **WHEN** the leader's checkout hold expires without payment, or the leader cancels it
- **THEN** the squad expires, all N units return to stock and no seat link can be joined
Test: services/internal/squad/lifecycle_test.go

### Requirement: Each seat has its own link
Each seat other than the leader's SHALL have a unique, unguessable link (128 bits) that opens that seat only and works for anyone with it, signed in or not. The leader MUST be able to copy or share each link and to replace the link of an unpaid seat, which makes the old link stop working at once (a friend who joined that seat without paying loses it). A link shows its squad's outcome for 30 days after the squad ended, then nothing.

#### Scenario: Friend opens a seat link
- **WHEN** a friend opens the link for seat 3 on their phone without an account
- **THEN** they see the event, the leader's display name, the all-in share price, the deadline countdown and how many seats are paid, with a Pay my share action
Test: apps/web/tests/e2e/squad-buy.spec.ts

#### Scenario: Replaced link
- **WHEN** the leader replaces the link of unpaid seat 3 and someone opens the old link
- **THEN** the page says the link is no longer valid, and the new link can be joined
Test: services/internal/squad/seats_test.go

#### Scenario: Guessed link
- **WHEN** someone requests a seat with a random token
- **THEN** the request fails with not found, and repeated failures from one client are rate limited
Test: services/internal/squad/seats_test.go, apps/web/tests/e2e/squad-buy.spec.ts

### Requirement: Each friend pays their own share
A friend SHALL take a seat by giving a display name and then pay the seat's share, or the first instalment of the product's instalment plan, through the normal checkout and payment flow (fake providers with failover, Apple/Google Pay, saved card or EPS Wallet), as a separate order for that seat. Their own cap MUST be checked before they can pay. A friend MAY leave a seat they took but did not pay, which gives it back to the squad.

#### Scenario: Friend pays in full
- **WHEN** a friend pays the share for seat 2 and the payment is confirmed
- **THEN** seat 2 is paid, a ticket is issued to that friend (account or guest), and everyone's squad page shows 2 of 4 paid
Test: services/internal/squad/pay_test.go, apps/web/tests/e2e/squad-buy.spec.ts

#### Scenario: Friend chooses instalments
- **WHEN** a friend picks the instalment plan and the first instalment is confirmed
- **THEN** seat 2 is paid, the ticket is issued, and the friend's order shows the remaining instalments
Test: services/internal/squad/pay_test.go

#### Scenario: Payment declined
- **WHEN** a friend's payment is declined
- **THEN** the seat goes back to open and the friend can try again with another method before the deadline
Test: services/internal/squad/pay_test.go

#### Scenario: Friend over their own cap
- **WHEN** a friend who already holds their cap of tickets for the event tries to take a seat
- **THEN** they are refused before any charge, and the seat stays open
Test: services/internal/squad/pay_test.go

#### Scenario: Over the cap at payment
- **WHEN** a friend's payment is confirmed but the friend reached their cap meanwhile
- **THEN** the payment is refunded and the seat opens again for another friend, its unit still held
Test: services/internal/squad/review_rules_test.go

#### Scenario: Friend leaves a seat
- **WHEN** a friend who took seat 2 cancels their seat order before paying
- **THEN** the unit stays held for the squad and the link opens again
Test: services/internal/squad/seats_test.go

### Requirement: One payer per seat and no double charge
A seat SHALL be paid at most once. While someone has taken a seat (for 10 minutes, at most until the deadline) or is paying for it, a second payer MUST be refused before any charge, and retries of the same payment MUST NOT charge twice. A friend whose time to pay ran out and whose seat someone else took MUST be refused before any charge.

#### Scenario: Two friends open the same link and pay at once
- **WHEN** two people press Pay my share on seat 3 at the same moment
- **THEN** one proceeds, the other is refused with "Someone is paying for this spot" and is never charged
Test: services/internal/squad/pay_test.go

#### Scenario: Double click and retry
- **WHEN** a friend double-clicks Pay or their phone retries the request
- **THEN** exactly one charge is made for the seat
Test: services/internal/squad/pay_test.go

#### Scenario: Seat taken over after a friend's time ran out
- **WHEN** a friend took a seat, let their 10 minutes pass, another friend took it, and the first then presses Pay
- **THEN** the first friend is refused before any charge
Test: services/internal/squad/pay_test.go

#### Scenario: No new payment past the deadline
- **WHEN** a friend presses Pay after the squad deadline although the seat's hold was extended by an earlier attempt
- **THEN** the payment is refused before any charge
Test: services/internal/squad/review_rules_test.go

#### Scenario: A payment racing the squad
- **WHEN** a wallet payment of a seat runs at the deadline against the squad's settle, or a late success runs against another friend taking the seat
- **THEN** neither fails on a deadlock, and the seat ends paid or released (or taken, with the late payment refunded), never both
Test: services/internal/squad/review_deadlock_test.go

#### Scenario: Same person on two seats
- **WHEN** a friend who took seat 2 opens the link of seat 3, or the leader opens a seat link
- **THEN** seat 2's order is returned for seat 2, seat 3 is refused because they already have an order in progress, and the leader is told the link is for a friend
Test: services/internal/squad/seats_test.go

### Requirement: Share price is locked at hold time
Every seat SHALL pay the all-in unit price of the snapshot the group hold was taken under, even if the price ladder steps up before the friend pays.

#### Scenario: Price steps up during the squad
- **WHEN** the price ladder moves GA from 300 to 350 RON after the squad was created at 300 RON
- **THEN** friends still pay 300 RON for their seats, and a new solo order pays 350 RON
Test: services/internal/squad/pay_test.go (a ladder step by units sold inside one snapshot)

### Requirement: Unpaid seats are released at the deadline
At the squad deadline the system SHALL release every unpaid seat back to stock and close the squad. A payment already in progress MUST keep its seat until it resolves (at most the payment attempt limit of 2 minutes). A payment confirmed for a seat after it was released, or after the seat went to someone else, MUST be refunded automatically and MUST NOT issue a ticket.

#### Scenario: Two of four paid at the deadline
- **WHEN** the deadline passes with seats 1 and 2 paid and seats 3 and 4 unpaid
- **THEN** 2 units return to stock, the squad closes, the paid tickets stay valid, and links 3 and 4 say the spot has expired
Test: services/internal/squad/expiry_test.go

#### Scenario: Payment in flight at the deadline
- **WHEN** a friend's payment for seat 3 is still pending at the deadline and is confirmed 40 seconds later
- **THEN** seat 3 is paid and its ticket issued
Test: services/internal/squad/expiry_test.go

#### Scenario: Late confirmation after release
- **WHEN** a confirmation arrives for a seat that was already released
- **THEN** the payment is refunded (simulated), no ticket is issued, and the friend's page says the spot expired and the money was returned
Test: services/internal/squad/expiry_test.go

#### Scenario: Worker down at the deadline
- **WHEN** the worker misses a squad's deadline
- **THEN** the sweep closes the squad and releases its unpaid seats within seconds of the worker returning, and no unit is double-released
Test: services/internal/squad/expiry_test.go

### Requirement: Leader can cover unpaid seats
Before the deadline the leader SHALL be able to pay for any unpaid seat a friend is not holding, each as its own order through the normal payment flow, with their contact details already filled in. Covered seats MUST issue tickets held by the leader. The unpaid shares of friends are never charged to the leader unless the leader covers them this way.

#### Scenario: Leader covers the last seat
- **WHEN** the leader covers seat 4 and the payment is confirmed
- **THEN** seat 4 is covered, the leader holds its ticket, and the squad is complete
Test: services/internal/squad/cover_test.go, apps/web/tests/e2e/squad-buy.spec.ts

### Requirement: A covered ticket goes where the leader sends it
Covering a seat SHALL give it a fresh claim link shown only to the leader (the link friends had stops working), which the leader can replace while the ticket is unclaimed. A signed-in friend who last took that seat MAY claim the ticket at once; anyone else asks, and the ticket moves only when the leader gives it. A claim MUST check the claimant's cap, works until the product's personalisation deadline or the event's end, and never once the ticket was scanned in.

#### Scenario: Friend claims a covered seat
- **WHEN** the friend who last took seat 4 opens its new claim link after it was covered and claims it
- **THEN** the old link no longer works, the ticket is reissued to the friend at a new generation, leaves the leader's wallet, and the friend can name it
Test: services/internal/squad/cover_test.go

#### Scenario: Someone else asks for a covered ticket
- **WHEN** a signed-in person who never took the seat claims a covered ticket from its link
- **THEN** they are told the leader must confirm, the leader's page shows "{name} wants this ticket" with "Give it to {name}", and the ticket moves only when the leader gives it; a ticket already scanned in never moves
Test: services/internal/squad/cover_test.go, apps/web/tests/e2e/squad-buy.spec.ts

#### Scenario: Claim above the claimant's cap
- **WHEN** a friend at their cap claims a covered ticket
- **THEN** the claim is refused, and a claimed ticket counts for the claimant and no longer for the leader
Test: services/internal/squad/review_rules_test.go

#### Scenario: Friend pays while the leader covers
- **WHEN** the friend's taking of seat 4 and the leader's cover run at the same time
- **THEN** only one gets the seat and can pay; the other is refused before any charge
Test: services/internal/squad/cover_test.go

### Requirement: Leader can release unpaid seats early
The leader SHALL be able to release unpaid seats before the deadline; released units MUST return to stock at once and their links MUST stop allowing anyone to join. A seat being paid MUST NOT be released.

#### Scenario: One friend drops out
- **WHEN** the leader releases seat 3
- **THEN** one unit returns to stock and seat 3's link says the spot was released
Test: services/internal/squad/seats_test.go

### Requirement: Each friend holds and names their own ticket
Each paid seat's ticket SHALL be held by the person who paid it and appear in their trip wallet (or their guest ticket link), and personalisation MUST be done by that holder. The leader MUST NOT see a friend's email, payment method or personal details, only the seat's state and the display name the friend chose; friends see the leader's display name and the paid count only, and a claimant never sees the order their ticket came from.

#### Scenario: Friend names their ticket
- **WHEN** a friend who paid seat 2 opens their ticket
- **THEN** their ticket is there with "Name this ticket", and the leader's wallet does not contain it
Test: apps/web/tests/e2e/squad-buy.spec.ts, services/internal/squad/pay_test.go

### Requirement: Erasure keeps other people's squad tickets
A person's erasure SHALL remove their names and cap ledger rows from squads without touching another person's seat or claimed ticket.

#### Scenario: Erasure keeps another person's claimed ticket
- **WHEN** a leader whose covered ticket a friend claimed erases their data, and then the friend does
- **THEN** the friend's cap ledger rows stay after the leader's erasure and go with the friend's
Test: services/internal/squad/review_rules_test.go

#### Scenario: Leader's view of the squad
- **WHEN** the leader opens the squad page
- **THEN** each seat shows only its state and the display name the friend chose, and friends' views show no other friend's name or link
Test: services/internal/squad/status_test.go

### Requirement: Live squad page
The squad page SHALL show, for the leader and for friends, the seats paid out of N, the time left and the squad's state, updated within 5 seconds of a change, in Romanian and English, on desktop and phone. It MUST say what happens at the deadline, show the leader's own cover in progress as theirs to continue, say why a released spot was released, and give a friend who took a seat the time left to pay it.

#### Scenario: Leader watches friends pay
- **WHEN** a friend pays on another phone while the leader has the squad page open
- **THEN** the leader's page shows the new paid count within 5 seconds without a reload
Test: apps/web/tests/e2e/squad-buy.spec.ts

#### Scenario: Squad page in Romanian
- **WHEN** a friend opens a seat link on a Romanian storefront
- **THEN** all labels, the countdown and the price are in Romanian with diacritics
Test: apps/web/tests/e2e/squad-buy.spec.ts

### Requirement: Squad pages poll cheaply
A squad page SHALL cost one read per poll when nothing changed, MUST not poll while hidden, and MUST slow down once the caller's own seat is settled.

#### Scenario: Polling cost
- **WHEN** a squad page polls with the version it holds and nothing changed, or its tab is hidden, or the caller's own seat is paid
- **THEN** the core answers "not modified", the page does not poll while hidden, and it slows to every 12 seconds once its seat is settled
Test: apps/web/tests/unit/squad-poll.test.ts

### Requirement: Squad events on the stream
The system SHALL write `squad.created`, `squad.seat_paid`, `squad.completed` and `squad.expired` to the outbox with the organiser, event, squad and seat counts, each once per change, so dashboards and webhooks can follow squads.

#### Scenario: Squad completes
- **WHEN** the last unpaid seat of a squad is paid
- **THEN** one `squad.seat_paid` and one `squad.completed` event are in the outbox, and settling the squad again writes none
Test: services/internal/squad/lifecycle_test.go
