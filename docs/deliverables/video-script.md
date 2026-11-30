# EPS demo video: script (draft 1)

**Length:** 5:00 at most. About 620 words of voiceover, at roughly 130 words a minute, leaves room for pauses.

**Recording:** Playwright records each scene as its own clip, with no audio. You record the voiceover over the cut. Times below are targets for the edited video.

**Rule for every scene:** only what really runs on https://eps-prototype.vercel.app. Simulated payments are labelled as simulated, and sample data as sample data.

---

## 0:00–0:20 · Hook
**On screen:** a black title card, "EPS: ticketing for every organiser". Then a fast cut of three phone screens: waiting room, ticket QR, squad board.

**VO:**
> Today a NIBIRU ticket is a named PDF. You can't pass it to a friend, the touts sell copies, and on-sale day is a refresh race. Here is what the same night looks like on EPS, a platform any organiser can open, with NIBIRU as organiser number one.

## 0:20–1:05 · Act 1: an organiser sets up a festival with AI
**On screen, desktop:**
1. Studio, then "Draft with AI". Type one sentence: *"Festival de jazz în Cluj, 2 zile, 3.000 de oameni, bilete de la 150 lei"*.
2. The progress list ticks Event, Tickets and Shop. Cut the wait; the elapsed counter stays visible, so the cut is honest.
3. The result: the "AI draft" banner, tiers and all-in prices.
4. Open in the builder. Change the accent colour, then Publish.
5. The live shop opens on a phone, in Romanian, with the all-in price on the card.

**VO:**
> An organiser writes one sentence. Claude drafts the event, the ticket tiers, the price ladder and a themed shop, but only as a draft. Nothing goes live until a person checks it. One tweak in the builder, publish, and the shop is live, in Romanian and English. Every price is the final price, so no fee appears at checkout.

## 1:05–2:20 · Act 2: on-sale day
**On screen:**
1. Studio, then Simulator. Start a rehearsal: 1,000 fans, 100 bots, and "provider A down for 45 s".
2. Split screen. On the left, the live dashboard: tickets sold, queue, paid %, failovers. On the right, a phone in the waiting room: "You're in line", position counting down, then admitted.
3. The provider A outage starts. The failover counter climbs while paid % stays high. The speed-up is labelled "4×".
4. End of the run: 2,072 tickets, 97% paid, 308 orders moved to provider B, 22 bots flagged, 0 real fans flagged.
5. Promoter leaderboard: Ana Ionescu's code ANA10 and link sales appear in about a second.

**VO:**
> On-sale day is where tickets usually break. This is a rehearsal against the real system: a thousand simulated fans, a hundred bots, and halfway through we switch off the main payment provider. Fans wait in a fair queue with signed passes, so nobody can jump the line. When the provider fails, payments move to the backup on their own, and ninety-seven percent of orders still go through. Bots get flagged; real fans don't. And the organiser sees every sale live, down to which influencer brought it.

## 2:20–3:35 · Act 3: the fan's night
**On screen:**
1. **Concierge (phone, RO).** The fan types *"weekend pentru 4, buget 600 lei de persoană"*, gets a suggested cart, and taps "Add to cart".
2. **Squad buy.** The leader starts a squad of 3 and shares the link. Two friends' phones join and each one pays their own share. The board turns to "3 of 3 paid".
3. **Ticket.** The rotating QR, with a refresh visible.
4. **Resale.** One friend can't go and lists the ticket at face value: "you receive 537,48 RON". A buyer on another phone buys it.
5. **Door.** The seller's old QR shows ✕ "This ticket was transferred or replaced"; the buyer's new QR shows ✓ "Valid".

**VO:**
> For the fan, the AI concierge turns "a weekend for four" into a cart, using real prices only. Friends buy together, and each pays their own share: if someone doesn't pay by the deadline, their seat goes back on sale and nobody gets charged for it. Tickets are rotating codes, so a screenshot is worthless. And if you can't go, you resell inside EPS at face value. The moment it sells, your old code dies at the door and the buyer gets a new one. No touts, no copies.

## 3:35–4:25 · Breadth: what makes organisers switch
**On screen** (a fast montage, about 8 s per item):
1. A ticket upgraded from GA to VIP, paying only the difference.
2. A lottery draw with its published seed and a "Check the draw" link.
3. A partner VIP shop opened with an access code on the same event.
4. A consenting-audience export, a signed webhook delivery and the marketplace page.
5. An AI assistant connected over MCP finds "Galaxia" and returns a cart link that opens the organiser's own shop.

**VO:**
> Around that core: upgrades, a lottery anyone can verify, partner shops on the same capacity, the organiser's own audience, webhooks, and a marketplace across organisers. And because the next ticket buyer may be an AI assistant, EPS speaks MCP. Claude or ChatGPT can find an event and hand the fan a cart in the organiser's own shop.

## 4:25–5:00 · How it's built, and what's next
**On screen:** a one-slide diagram: Next.js on Vercel in Frankfurt, the Go data plane on Kubernetes in Amsterdam, Postgres on Neon, Redis, all in the EU. Then the step 12 k6 numbers. End card: the URL.

**VO:**
> Under the hood, a Go data plane on Kubernetes handles the rush, and everything stays in the EU. Load tests measured [X] requests a second with [Y] milliseconds at p95, which puts a hundred-thousand-fan on-sale within [Z] nodes. Built in forty-eight hours, by one person and a team of AI agents, with every step reviewed adversarially before it shipped. EPS: open to every organiser, fair to every fan.

`[X] [Y] [Z]` are filled in from the step 12 measurements.

---

## How it will be recorded (step 13)
- **One Playwright script per scene,** in `scripts/demo/`. Desktop runs at 1920×1080 and phones as iPhone 13, using `recordVideo` and a small `slowMo`. Pauses are scripted, so every action is readable.
- **A visible cursor:** a dot drawn on the page, because headless browsers record no pointer.
- **Split screens** (dashboard + waiting room, squad phones, door + phone) are composed with ffmpeg from separate clips.
- **Output:** one MP4 per scene in `demo-out/`, plus a rough cut. You record the voiceover against the scene timings and can re-time any clip without re-recording the others.
- **Production setup the clips need:**
  - the VIP partner shop;
  - a rehearsal with promoter links;
  - a labelled sample event dated within the door window. The production door only opens 7 days before an event, and Galaxia is in July 2027.
- **AI wait:** the real copilot run takes about a minute, so that clip is trimmed in the cut. The elapsed counter stays on screen so the cut is honest.
