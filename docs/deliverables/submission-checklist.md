# Submission checklist

## Links

| What | Where |
|---|---|
| Prototype (production) | https://eps-prototype.vercel.app |
| Demo video (5:00 or less) | _to be added by the owner after upload: VIDEO LINK_ |
| Vision, one A4 page | `docs/deliverables/vision.en.pdf` and `docs/deliverables/vision.ro.pdf` (sources: `vision.en.md`, `vision.ro.md`) |
| Repository | https://github.com/buzandanalexandru/eps-prototype (if it is private, the owner grants the interviewers read access) |
| Load numbers | https://eps-prototype.vercel.app/scale (raw results in `load/results/`) |
| What comes next | https://eps-prototype.vercel.app/roadmap |

## How interviewers try it

- **As the demo organiser (NIBIRU, sample data):** open `/sign-in` and press **Continue as demo organiser**. No password: the button signs in to the shared sample organiser. Other visitors may use it at the same time.
- **As a fan:** open `/sign-in` and press **Continue as demo fan** (a new fan each time), or buy as a guest in any shop.
- **As a new organiser:** sign in as a demo fan, open Studio and follow the two onboarding steps; then try the AI copilot.
- **Places to start:** the NIBIRU shop `/s/nibiru/en/e/galaxia-2027` (AI concierge, squad buy, resale); the partner shop `/s/nibiru/en/e/galaxia-2027/partner` (access code `PARTNERVIP`); the sample night `/s/sample-nights/en/e/sample-night-dec-2026` (its door page is open, see `demo-reset.md`); Studio → Events → Promenada access 2027 → Sale moments → Rehearse with simulated fans; `/marketplace`; `/scale`. The language follows the RO / EN switch in the header.

## What is simulated

- **Payments:** two simulated providers (A and B) with a hosted card page, Apple Pay and Google Pay stand-ins and instalments; no real money moves and no card data reaches EPS. Payouts and the wallet's e-money are simulated too.
- **Data:** the NIBIRU catalogue (Galaxia, Promenada and the rest) is sample data and labelled "Sample data" on every shop and Studio page; so are the demo organisations made in the video ("(demo)" in their names).
- **On-sale rehearsals:** simulated fans and bots sending real HTTP requests through production; their sales are labelled simulated and never owe commission.
- **One-time codes** for risky buyers, and email delivery (a demo mailbox), are simulated.
- **AI:** real Claude calls on production (copilot and concierge), labelled; it only drafts and suggests.
- **100,000 fans:** not run. `/scale` labels every number Measured (one pod), Simulated (the production rehearsal) or Calculated.

## Final checks

- [x] The video's numbers, the transcript, both visions and `/scale` agree (step 12 results).
- [x] Both vision PDFs are one A4 page; the Romanian one uses ș and ț with a comma below.
- [x] No secrets, keys or real personal data in the documents or the video frames (fans in the video are made-up names with `example.test` or demo addresses).
- [ ] The owner records the voiceover from `voiceover-transcript.md`, mixes it over the rough cut, uploads the video (unlisted) and fills in the link above.
- [ ] Every link above opens in a private window (check after the upload).
