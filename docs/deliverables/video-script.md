# EPS demo video: script, shot list and recording plan

**Length:** 4:55 in the rough cut (hard cap 5:00). The voiceover text is in `voiceover-transcript.md` (one block per scene, about 460 words); the owner records it over the cut.

**Rule for every shot:** only what really runs on https://eps-prototype.vercel.app. Payments use the simulated providers and say so on screen; NIBIRU's catalogue and the extra demo data are labelled as sample data; speed-ups and trimmed waits are labelled in the frame.

**Numbers:** the same as `/scale` (step 12), with its labels. Measured: one gateway pod held 300 requests/s with no errors (a floor); in the failover run at 6 orders/s, provider A was killed mid-run and all 901 orders were paid, 541 via provider B, none charged twice. Simulated: the production rehearsal (1,000 clients, 10% bots, provider A down for 45 s, 97.3% of orders where Pay was pressed were paid, 22 of 100 bots flagged, 0 real fans flagged). Calculated: we did not run 100,000 clients; from one-pod numbers the first limits are Redis (needs Redis Cluster) and Postgres (needs more than one 8-CPU primary), so the safe queue clears 100,000 fans in about 13 minutes. The load test found and fixed a real bottleneck (the outbox purge). The voiceover never quotes a pod count for 100,000 fans or a 5-minute figure; the `/scale` page on screen shows its Calculated pod counts next to the 13-minute line.

## Shot list (rough cut)

Times are those of `demo-out/rough-cut.mp4`; `scripts/demo/compose.py` writes the exact ones to `demo-out/timeline.txt`.

| Time | Scene | Screen and URL | What happens | On-screen text |
|---|---|---|---|---|
| 0:00 | Hook | Title card, then phone (RO) `/s/nibiru/ro/e/galaxia-2027` | The NIBIRU sample shop scrolls: all-in prices, sample data banner | "Live prototype · sample data labelled · simulated payments only" |
| 0:19 | Act 1 | Desktop `/studio/copilot` (a fresh demo organiser) | One-sentence RO brief, the copilot drafts event, tiers and shop; "AI draft" with all-in prices | "AI run trimmed: it took 16 s" |
| | | Desktop `/studio/builder` | Primary colour changed, Publish: "Version 1 is live" | |
| | | Phone (RO) `/s/<new shop>/ro` | The published shop and its event | |
| 0:57 | Act 2 | Desktop `/studio/sales/<Promenada general sale>/simulator` | Rehearsal settings: 1,000 fans, 10% bots, provider A outage 45 s, 30% via Ana's link | |
| | | Split: `/studio/sales/<rehearsal>/live` + a fan's phone on the shop | Queue, admissions, sales, failovers rise; the dashboard flags the provider A outage | "4x speed" on both; phone captioned "Fan view" |
| | | Split: Galaxia promoters leaderboard + phone (RO) via Ana's link | Code ANA10 applied, simulated card approved, leaderboard moves (about 0.3 s) | "1.5x" |
| 1:59 | Act 3 | Phone (RO) Galaxia | AI concierge: "weekend pentru 4, buget 600 lei de persoană" → suggested cart → added | "1.6x" |
| | | Phone (EN) Galaxia `/squad` | Leader starts a squad of 3 and pays their share | "2x" |
| | | Three phones | Two friends (one RO) pay from their links; board "3 of 3 paid" | "2.5x" |
| | | Phone (EN) `/wallet/tickets/<id>` on the sample night | Rotating code (15 s), "Sell at face value", listed | "Sample event" |
| | | Phone (RO) sample night shop | Another fan buys the resale ticket and gets a new code | |
| | | Split: desktop `/door/<sample night>` + buyer's phone | Old code: ✕ "This ticket was transferred or replaced"; new code: ✓ "Valid" | |
| 3:25 | Breadth | Phone, phone, desktop, desktop, desktop | Upgrade GA→VIP (pay the difference); partner VIP shop with code PARTNERVIP; webhooks; marketplace; a live MCP call → cart link → Galaxia with 2 tickets in the cart | One caption each |
| 4:06 | How far it goes | Desktop `/scale` | Gateway table, failover, production rehearsal, the maths, what binds first | "Measured · Simulated · Calculated" |
| 4:43 | Close | Cards | Architecture in one card (all EU), end card with the URL | |

## Recording plan

- **Scripts:** `scripts/demo/` (Node + Playwright, run from the repo root against production; `DEMO_BASE` overrides the URL). `setup.js` first (see `demo-reset.md`), then `act1.js`, `act2.js`, `promoter.js`, `act3.js`, `breadth.js`, `scale.js`; each writes `demo-out/raw/<clip>.webm` plus a `<clip>.json` of marks (seconds into the clip, and the wall-clock start for aligning split screens). `compose.py` builds the scenes, the rough cut and the voice mix; `voice.py` makes the Piper draft voice.
- **Browsers:** desktop at 1280×720 CSS pixels, upscaled to 1920×1080 in the cut (1920-wide pages made the Studio text too small to read); phones as iPhone 13 (390×664), framed on a dark background. Each clip starts signed in (sign-in happens off camera in a separate context).
- **Cursor and pace:** a red dot drawn on the page follows the pointer (headless video has none); every click glides the pointer, pauses, clicks; typing is paced; `slowMo` 60 ms.
- **Honest edits:** waits are cut or sped up only with a label in the frame; the copilot's real duration is printed; nothing is staged with fake data or mock pages, except the MCP scene's request log, which is a page drawn by the script from a live call made the same second.
- **Re-recording:** any scene can be re-run alone (`node scripts/demo/act3.js squad`, `resale`, `concierge`; `breadth.js upgrade|webhooks|partner|mcp`) and `compose.py` re-run; the voice draft follows the new scene starts.
- **Export:** H.264 MP4, 30 fps; the owner records the voice, mixes it over `rough-cut.mp4` and uploads the result (unlisted).
