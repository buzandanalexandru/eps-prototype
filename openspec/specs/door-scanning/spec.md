# door-scanning Specification

## Purpose
Lets an organiser's door staff scan rotating ticket codes on a phone at the gate, verify them offline with the published public key, reject screenshots, old and reissued codes, and record each entry once.

## Requirements

### Requirement: Door page for the organiser's staff only
The door page SHALL be usable only by the owner, admins and box office staff of the event's organiser, and only from 7 days before the event starts until 1 day after it ends. Preparing a device MUST download, while online, the public ticket keys, the event's sync package (revocations, entries, holder names) and the server time.

#### Scenario: Box office prepares a device
- **WHEN** a box office member (or the owner or an admin) of the organiser opens the door page for their event and presses Prepare this device
- **THEN** the device stores the keys, the sync package and the clock offset, and shows Ready to scan
Test: apps/web/tests/e2e/door-scanning.spec.ts

#### Scenario: Staff of another organiser
- **WHEN** a signed-in member of another organiser opens the door page for this event
- **THEN** access is refused and no event data is downloaded
Test: services/internal/door/access_test.go

#### Scenario: Door opened weeks before the event
- **WHEN** staff open the door page more than 7 days before the event starts or more than 1 day after it ends
- **THEN** the core refuses with "The door opens a week before the event and closes a day after it." and nothing is downloaded
Test: services/internal/door/review_test.go

### Requirement: Door devices hold a revocable token
Preparing a device SHALL register it and give it a short-lived device token bound to the staff member, the event and the device; sync and upload MUST require that token, and the organiser's owner or an admin MUST be able to revoke a device from Studio. A device whose token is refused or revoked, a device that is signed out and a device 12 hours after the event's end MUST delete everything it stored for the event.

#### Scenario: Sync without the device token
- **WHEN** a request to sync or upload carries no device token, an expired one or one for another event or staff member
- **THEN** the core refuses it with 401 and the device deletes its data
Test: services/internal/door/review_test.go

#### Scenario: Studio revokes a device
- **WHEN** the organiser's owner or an admin revokes a door device in Studio's door summary
- **THEN** its next sync is refused, the device says its data is deleted, and it opens unprepared afterwards
Test: apps/web/tests/e2e/door-scanning.spec.ts

### Requirement: Codes are verified offline
A prepared door device SHALL verify each code with no network: the signature with the published key for its key ID, the event, the generation against known revocations, and the time window against its corrected clock. It MUST accept only the current window and one window either side.

#### Scenario: Valid live code in airplane mode
- **WHEN** a prepared device with no network scans the live code on a holder's phone
- **THEN** it shows a full-screen green Valid with the product and the holder's name if the ticket is named
Test: apps/web/tests/e2e/door-scanning.spec.ts

#### Scenario: Screenshot from a minute ago
- **WHEN** the device scans a code whose window is two or more windows before its current window
- **THEN** it shows red "Code expired: this looks like a screenshot or an old code"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Phone clock slightly fast
- **WHEN** the device scans a code from the next window
- **THEN** it is accepted
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Code from further in the future
- **WHEN** the device scans a code two or more windows ahead of its current window
- **THEN** it is rejected as not yet valid
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Ticket for another event
- **WHEN** the device scans a valid code for a different event
- **THEN** it shows red "Ticket for another event"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Forged or altered code
- **WHEN** the device scans a code with a bad signature or an unknown key ID
- **THEN** it shows red "Not a valid ticket"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Reissued ticket
- **WHEN** the device has synced a revocation for generation 1 of a ticket and scans a generation 1 code
- **THEN** it shows red "This ticket was transferred or replaced"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Suspended ticket
- **WHEN** the device has synced a suspension for a ticket and scans its code
- **THEN** it shows red "Ticket suspended: send the holder to the help desk"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Day ticket on another day
- **WHEN** the device scans a valid code of a day ticket for another day of the event
- **THEN** it shows red "Ticket for <day>" with that day, and the result screen shows the ticket's day
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Ticket bought after the device was prepared
- **WHEN** a ticket is issued after the device downloaded its manifest and the device has synced since
- **THEN** the device knows the ticket's product and day from the feed and admits its live code
Test: apps/web/tests/unit/door-verify.test.ts

### Requirement: One entry per ticket
A device SHALL admit each ticket once and reject a later scan of it with the time and gate of the first entry. When entries from several devices meet at sync, the server MUST keep the first by device time and record any duplicate as a conflict shown to the organiser.

#### Scenario: Same ticket twice on one device
- **WHEN** a device scans a valid code for a ticket it has already admitted
- **THEN** it shows red "Already scanned at 21:04 at Gate B"
Test: apps/web/tests/unit/door-verify.test.ts

#### Scenario: Two offline devices admit the same ticket
- **WHEN** two devices admit the same ticket while offline and then both sync
- **THEN** the server records one entry and one conflict, and both devices show the conflict in their log
Test: services/internal/door/sync_test.go

### Requirement: The server decides each uploaded entry
The core SHALL decide every uploaded scan against the ticket's current state: a scan of a generation that was replaced, or of a ticket that is cancelled or suspended, MUST be stored as rejected and reported to the devices as a late revocation, never counted as an entry. Device scan times MUST be clamped between the device's registration and the server's time, and uploads MUST never deadlock with other writers of the event's feed.

#### Scenario: Offline device admitted a ticket transferred meanwhile
- **WHEN** a device that had not synced admits generation 1 of a ticket already reissued as generation 2, then uploads
- **THEN** the scan is stored as rejected with reason stale, no entry is recorded, and the feed carries a late-revoked conflict
Test: services/internal/door/review_test.go

#### Scenario: Upload racing an issue on the same event
- **WHEN** a device uploads entries while the issuer writes feed rows for the same event
- **THEN** both commit without a deadlock
Test: services/internal/door/deadlock_test.go

### Requirement: Door summary in Studio
Each device SHALL upload how many scans it refused by reason, and Studio's door summary MUST show the event's entries, conflicts, refusals on devices and on the server, and each device with its gate, last sync (stale after 10 minutes) and a revoke action.

#### Scenario: Organiser reads the door summary
- **WHEN** a device has admitted a ticket, refused a repeat scan and uploaded, and the organiser opens the event's door summary
- **THEN** it shows the entry, the device's refusal by reason and the device with its gate and last sync
Test: services/internal/door/review_test.go, apps/web/tests/e2e/door-scanning.spec.ts

### Requirement: Works offline and syncs when online
The door page SHALL load and scan with no network after the device is prepared. Scans MUST be stored on the device first and uploaded idempotently when online; while online the device MUST fetch new revocations and other devices' entries at least every 30 seconds and show the time since its last sync, with a warning after 10 minutes.

#### Scenario: Reload with no network
- **WHEN** a prepared device reloads the door page in airplane mode
- **THEN** the page opens from cache and scans still verify
Test: apps/web/tests/e2e/door-scanning.spec.ts

#### Scenario: Scans uploaded after reconnect
- **WHEN** a device that scanned 20 tickets offline gets a network again
- **THEN** all 20 entries reach the server exactly once, even if the upload is retried
Test: services/internal/door/sync_test.go

#### Scenario: Stale sync warning
- **WHEN** a device has not synced for more than 10 minutes
- **THEN** the header turns amber and says how long ago it last synced
Test: apps/web/tests/unit/door-verify.test.ts

### Requirement: Clock correction
The door device SHALL measure the offset between its clock and the server's at every sync and verify windows with the corrected time. A device that has never measured its offset MUST show a warning.

#### Scenario: Door phone clock is two minutes slow
- **WHEN** a device whose clock is two minutes slow has synced and scans a live code
- **THEN** the code is accepted
Test: apps/web/tests/unit/door-verify.test.ts

### Requirement: Clear scan feedback in the staff's language
Each scan SHALL give a full-screen green or red result with a short reason in Romanian or English, a sound and a vibration where the device supports it, and return to scanning within two seconds. The result MUST show before the scan is written to the device's storage.

#### Scenario: Rejected scan in Romanian
- **WHEN** a device set to Romanian rejects a screenshot
- **THEN** it shows a red result with the reason in Romanian with diacritics, then returns to the camera
Test: apps/web/tests/e2e/door-scanning.spec.ts

### Requirement: Reading codes with the camera
Codes SHALL be read with the camera or from an image, through BarcodeDetector where the browser has it and otherwise through the jsQR decoder, or typed in. Detection MUST pause while a result shows, and a camera frame of a ticket this device admitted less than 10 seconds ago MUST NOT show a second result.

#### Scenario: Picture of the code on a phone without BarcodeDetector
- **WHEN** staff on a browser without BarcodeDetector scan a picture of the holder's live code
- **THEN** jsQR reads it and the device shows green Valid
Test: apps/web/tests/e2e/door-scanning.spec.ts

#### Scenario: Holder still in front of the camera
- **WHEN** the camera keeps seeing a ticket it admitted 3 seconds ago
- **THEN** no red "Already scanned" result is shown; a typed code of the same ticket still shows it
Test: apps/web/tests/unit/door-verify.test.ts
