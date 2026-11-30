# Demo reset

The demo runs on production's shared sample organiser (NIBIRU, "Sample data"). Nothing here deletes data; "reset" means getting back to a state where every scene works again.

## Before a recording

1. `node scripts/demo/setup.js [YYYY-MM-DD]` (as the demo organiser, through the app; idempotent, it skips what exists):
   - brand **Sample Club Nights** (`/s/sample-nights`) with the event **Sample night at Promenada (demo data)**, General Access RON 123 all-in, resale on (closes 120 min before, fee RON 5), published;
   - on Galaxia 2027: the hidden product **VIP partner access**, the access-only shop `partner` and its access code **PARTNERVIP**, NIBIRU Festivals republished;
   - on Promenada access 2027: promoter **Ana Ionescu** (influencer, 10%), code **ANA10**, one tracked link (used by the rehearsal's simulated fans).
2. **Door window:** the door page only opens 7 days before an event. The sample night is set by the date argument (default: 5 days from today). After that date passes, run `setup.js` with a new date: it creates nothing twice, so first change the existing event's dates in Studio (Events → Sample night → Details), or give the new date to a fresh copy by editing the event address in the script.
3. **Rehearsal:** nothing to do. Starting a run on a used rehearsal resets it (full stock, empty queue). Only one rehearsal runs at a time in the environment; `act2.js` waits and retries if another is running.
4. **Fresh fans and organisers:** every scene signs in with "Continue as demo fan", which creates a new user each time, so tickets, squads and resale listings never collide with an earlier take. Act 1 creates a new demo organisation ("Cluj Jazz Nights (demo)") per take.
5. **Quick check (2 minutes):** `/s/nibiru/en/e/galaxia-2027` shows tickets; `/s/nibiru/en/e/galaxia-2027/partner` asks for a code; `/s/sample-nights/en/e/sample-night-dec-2026` shows tickets and its date is within 7 days; `/scale` loads.

## What accumulates

Each take adds simulated orders, resale sales and demo users to the sample organiser, and one demo organisation per Act 1 take. They are sample data and harmless; leave them. Do not delete production data or Neon branches to "clean up".
