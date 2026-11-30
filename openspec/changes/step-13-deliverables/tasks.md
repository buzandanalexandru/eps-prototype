# Tasks

## 1. Demo data and reset

- [ ] 1.1 `scripts/demo/setup.js` creates on production, as the demo organiser and through the app, the labelled sample data the scenes need: a VIP partner shop with an access code on Galaxia, promoter Ana Ionescu (code ANA10, tracked link) on the rehearsed sale's event, and a sample event dated inside the door window with resale on; verify by running it twice (idempotent) and opening each URL
- [ ] 1.2 Write `docs/deliverables/demo-reset.md` (lean: what the setup script does, how to reset the rehearsal, what to re-run before a new recording)

## 2. Video

- [ ] 2.1 Move the draft script and transcript into `docs/deliverables/` (one source of truth) and replace the [X] [Y] [Z] placeholders with the step 12 numbers from `/scale`, labelled Measured / Simulated / Calculated
- [ ] 2.2 Playwright scene scripts in `scripts/demo/` record each scene on production (recordVideo, cursor dot, slowMo, scripted pauses); verify each clip by extracting frames and checking it shows the behaviour it claims with no error on screen
- [ ] 2.3 Compose split screens, title and end cards and `demo-out/rough-cut.mp4` with ffmpeg; verify the cut is 5:00 or less
- [ ] 2.4 Regenerate the free-voice draft (Piper) from the final transcript, one clip per scene at the cut's scene starts; output `demo-out/rough-cut-with-draft-voice.mp4` and `demo-out/voiceover-draft.mp3`

## 3. Vision

- [ ] 3.1 Draft `docs/deliverables/vision.en.md` answering the four questions, with numbers taken from `/scale` only
- [ ] 3.2 Render it to one A4 page (`scripts/vision-pdf.js`, Playwright `page.pdf`); verify the page count is 1
- [ ] 3.3 Translate to `docs/deliverables/vision.ro.md` with correct diacritics; verify one A4 page and no cedilla forms (ş, ţ)

## 4. Submission

- [ ] 4.1 Write `docs/deliverables/submission-checklist.md` (production URL, video placeholder for the owner's upload, vision PDFs, repo link, demo organiser sign-in for interviewers, what is simulated)
- [ ] 4.2 Consistency pass: script, transcript, vision and `/scale` use the same numbers and labels; sample data labelled; no secret or personal data in documents or video frames
- [ ] 4.3 `npx openspec validate --all --strict`, then open the PR `step-13-deliverables` (not merged by the builder)

## Deviations from the original plan

- The video is recorded scene by scene with Playwright on production, not as four human screen-recorded takes; there are no "recorded earlier" backups because every clip is a scripted recording.
- The owner records the voiceover from `voiceover-transcript.md` and uploads the final video; this step uploads nothing (task 2.5 of the plan dropped).
- `shot-list.md` and `recording-plan.md` are folded into `video-script.md` (one source of truth).
- The demo reset is a document plus the idempotent setup script, not a Neon branch reset: the demo organiser lives on production's shared sample data, and nothing destructive is run there.
- No rehearsal of a human run with a stopwatch; the rough cut's length is the timing check.
- The adversarial review and merge happen after hand-off, outside this builder's run.
