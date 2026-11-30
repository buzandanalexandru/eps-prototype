# Tasks

## 1. Demo data and reset

- [x] 1.1 `scripts/demo/setup.js` creates on production, as the demo organiser and through the app, the labelled sample data the scenes need: a VIP partner shop with an access code on Galaxia, promoter Ana Ionescu (code ANA10, tracked link) on the rehearsed sale's event, and a sample event dated inside the door window with resale on; verify by running it twice (idempotent) and opening each URL
- [x] 1.2 Write `docs/deliverables/demo-reset.md` (lean: what the setup script does, how to reset the rehearsal, what to re-run before a new recording)

## 2. Video

- [x] 2.1 Move the draft script and transcript into `docs/deliverables/` (one source of truth) and replace the [X] [Y] [Z] placeholders with the step 12 numbers from `/scale`, labelled Measured / Simulated / Calculated
- [x] 2.2 Playwright scene scripts in `scripts/demo/` record each scene on production (recordVideo, cursor dot, slowMo, scripted pauses); verify each clip by extracting frames and checking it shows the behaviour it claims with no error on screen
- [x] 2.3 Compose split screens, title and end cards and `demo-out/rough-cut.mp4` with ffmpeg; verify the cut is 5:00 or less
- [x] 2.4 Regenerate the free-voice draft (Piper) from the final transcript, one clip per scene at the cut's scene starts; output `demo-out/rough-cut-with-draft-voice.mp4` and `demo-out/voiceover-draft.mp3`

## 3. Vision

- [x] 3.1 Draft `docs/deliverables/vision.en.md` answering the four questions, with numbers taken from `/scale` only
- [x] 3.2 Render it to one A4 page (`scripts/vision-pdf.js`, Playwright `page.pdf`); verify the page count is 1
- [x] 3.3 Translate to `docs/deliverables/vision.ro.md` with correct diacritics; verify one A4 page and no cedilla forms (ş, ţ)

## 4. Submission

- [x] 4.1 Write `docs/deliverables/submission-checklist.md` (production URL, video placeholder for the owner's upload, vision PDFs, repo link, demo organiser sign-in for interviewers, what is simulated)
- [x] 4.2 Consistency pass: script, transcript, vision and `/scale` use the same numbers and labels; sample data labelled; no secret or personal data in documents or video frames
- [x] 4.3 `npx openspec validate --all --strict`, PR `step-13-deliverables` (#16), one adversarial reviewer, fixes, squash-merged as `43be144`

## Deviations from the original plan

- The video is recorded scene by scene with Playwright on production, not as four human screen-recorded takes; there are no "recorded earlier" backups because every clip is a scripted recording.
- The owner records the voiceover from `voiceover-transcript.md` and uploads the final video; this step uploads nothing (task 2.5 of the plan dropped).
- `shot-list.md` and `recording-plan.md` are folded into `video-script.md` (one source of truth).
- The demo reset is a document plus the idempotent setup script, not a Neon branch reset: the demo organiser lives on production's shared sample data, and nothing destructive is run there.
- No rehearsal of a human run with a stopwatch; the rough cut's length is the timing check.
- The adversarial review and merge happen after hand-off, outside this builder's run.
- The lottery is left out of the breadth montage: creating a lottery on Galaxia in production returned `invalid_request` (the Studio form's defaults, with and without a later opening time), so the video makes no lottery claim. To be looked at separately.
- The desktop is recorded at 1280×720 CSS pixels and upscaled to 1920×1080: at a 1920-wide viewport the Studio text was too small to read on video.

## Check results

- 1.1: `setup.js` run twice on production; the second run created nothing ("exists" for brand, event, shop, code; publish returned the same version). Partner shop asks for a code; the sample night's shop sells at RON 123.00 all-in; its door page opens.
- 2.2: every clip checked from extracted frames: copilot draft and publish ("Version 1 is live"), rehearsal run (2,073 tickets, 97.3% of orders where Pay was pressed paid, 83 failovers, 22 bots flagged, 0 real fans; the phone went pre-queue → waiting → admitted), leaderboard moved 0.26 s after the paid order, concierge suggestion (RO), squad "3 of 3 paid", resale listed at face value, door ✕ "This ticket was transferred or replaced" then ✓ "Valid", upgrade "you pay the difference", partner code applied, live MCP cart link opening Galaxia with 2 tickets. No error page on screen; no console errors logged by the scene scripts.
- 2.3: `rough-cut.mp4` 4:54.9.
- 2.4: Piper draft voice, seven blocks (161 s of speech) at the scene starts; `rough-cut-with-draft-voice.mp4` 4:54.9 with audio.
- 3.2 / 3.3: `node scripts/vision-pdf.js` → en: 1 page, ro: 1 page; the Romanian text holds only U+0219 ș and U+021B ț (no ş ţ).
- 4.2: script, transcript, visions and `/scale` use the same figures (300 requests/s per gateway pod measured; failover 901 paid, 541 via B, 0 double charges; rehearsal 97.3%, 22 bots, 0 fans; 100,000 calculated, Redis and Postgres bind first, about 13 minutes); none quotes 93 pods or 5 minutes. The `/scale` page itself, shown in the last scene, prints its calculated pod counts.
