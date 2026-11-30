# Step 13: Deliverables

**Demo act:** all three acts and the architecture close: this step turns the working prototype into the submission (the video of at most 5 minutes and the vision of at most one page).
**Features:** none new. It presents C10 (NIBIRU as organiser #1), the three acts from `feature-scope.md` decision 1, and the numbers from step 12 (I3).
**Decisions:** none new; the vision explains S2, P1, P3, O1–O7, U3, U4, R1–R3 and the load story rule in `architecture.md`.

## Why

The challenge is judged on three things: the prototype, a video of at most 5 minutes and a vision of at most one page. The prototype only counts if the video shows it clearly and the vision answers the four questions asked: what next-gen means and why, what to build in the first 6 months, how the platform survives 100,000 people in 10 minutes with bots and failing payments, and what team is needed. Both must use the same honest numbers as the `/scale` page, and the demo must be repeatable from a clean state.

## What Changes

- `docs/deliverables/video-script.md`: the narrated script (hook, three acts, breadth montage, how it's built), with timings and a hard cap of 5:00, plus the shot list and recording plan in the same file (one source of truth; no separate `shot-list.md` or `recording-plan.md`).
- `docs/deliverables/voiceover-transcript.md`: the voiceover text per scene, read by the owner, who records the voice track.
- `scripts/demo/`: Playwright scene scripts that record each scene on production as its own clip (desktop 1920×1080, phones as iPhone 13, a visible cursor dot, scripted pauses), a setup script that creates the labelled sample data the scenes need, and ffmpeg composition into a rough cut; output in `demo-out/` (git-ignored).
- A free-voice draft of the voiceover (Piper), mixed into a second rough cut, so the owner can judge timing before recording.
- `docs/deliverables/demo-reset.md`: how to get back to a clean demo state.
- `docs/deliverables/vision.en.md` and `docs/deliverables/vision.ro.md`, each rendered to a one-page A4 PDF by `scripts/vision-pdf.js`.
- `docs/deliverables/submission-checklist.md`: links, the demo organiser sign-in for interviewers, what is simulated.

The owner records the voiceover and uploads the final video; nothing is uploaded by this step.

## Capabilities

### New Capabilities
None: this step changes no system behaviour, so `.openspec.yaml` sets `skip_specs: true`.

### Modified Capabilities
None.

## Impact

- Documents under `docs/deliverables/`, demo scripts under `scripts/demo/`, `scripts/vision-pdf.js`; video files stay in the git-ignored `demo-out/` and the owner uploads the final cut.
- Labelled sample data added on production through the app as the demo organiser (see `demo-reset.md`).
- No code paths, specs or dependencies change.

## Status

**Done, 30 Nov 2026.** Merged as `43be144` (PR #16).

**Built:**
- Demo setup and recording scripts in `scripts/demo/`: `setup.js`, scene scripts for acts 1 to 3, breadth and scale, `compose.py` (ffmpeg) and `voice.py` (Piper draft).
- A 4:55 rough cut in the git-ignored `demo-out/`, with one MP4 per scene and a draft-voice version.
- `docs/deliverables/`:
  - `video-script.md` (script, shot list and recording plan);
  - `voiceover-transcript.md`;
  - `vision.en`/`vision.ro` `.md` and `.pdf`, one A4 page each;
  - `demo-reset.md` and `submission-checklist.md`.

**Numbers:** the same as `/scale`. Measured 300 req/s per gateway pod; 901 paid through the failover with none charged twice. Simulated rehearsal: 97.3% paid, 22 of 100 bots flagged. Calculated: Redis and Postgres bind first, and the safe queue clears 100k in about 13 minutes.

**Production sample data added (labelled):**
- "Sample Club Nights" with a 5 Dec 2026 event for the door scene;
- the Galaxia partner shop `partner` with code `PARTNERVIP`;
- promoter Ana Ionescu with code `ANA10`;
- demo orders, fans and two "Cluj Jazz Nights (demo)" organisations.

Republishing the NIBIRU shop also made two earlier labelled AI drafts live.

**Deviations:**
- Scenes are recorded with Playwright; the owner records the voiceover and uploads the video.
- The lottery shot was dropped: creating a lottery on production returns `invalid_request`.
- No audience-export shot, for privacy.
- Desktop recorded at 1280×720 and upscaled.

**Review fixes (one adversarial reviewer):**
- The Act 2 phone is captioned "Fan view", and the voiceover no longer claims it is in the queue.
- The 97% is attributed to the full production rehearsal.
- The scale voiceover is trimmed to fit its scene.

**Known limits:**
- The simulator page still shows the step 5 sandbox estimate (about 4,000 req/s per gateway).
- `/scale` on screen shows its Calculated pod counts.
- The door scene works only within 7 days of the sample night.

**Checks:**
- `openspec validate --all --strict` 42/42.
- Both vision PDFs are 1 page; no cedilla diacritics.
- Reviewer: every number matches `scale-results.json` and `/scale`; 12+ sampled frames show no errors or personal data.
- CI green on PR #16.
