# EPS demo voiceover: transcript for recording

Read each block over its scene. The scene start times are those of `demo-out/rough-cut.mp4` (printed by `scripts/demo/compose.py` into `demo-out/timeline.txt`); the free-voice draft (`demo-out/voiceover-draft.mp3`, Piper) places each block at the same start, so you can judge the timing before recording. About 460 words.

Numbers follow `/scale` and its labels: **Measured** (k6 on one pod), **Simulated** (the in-system rehearsal in production), **Calculated** (arithmetic from the measured numbers). Never "93 pods" or "5 minutes".

## Hook

Today a NIBIRU ticket is a named PDF. You can't pass it to a friend, touts sell copies, and on-sale day is a refresh race. This is EPS: one ticketing platform any organiser can open, with NIBIRU as organiser number one. Everything you see runs on the live prototype, with sample data and simulated payments.

## Act 1: an organiser sets up a festival with AI

A new organiser writes one sentence. Claude drafts the event, the ticket tiers, the prices and a themed shop, but only as a draft: nothing goes live until a person checks it. We trimmed the wait, and the counter shows it. One tweak in the builder, publish, and the shop is live, in Romanian and English. Every price is the final price, so no fee appears at checkout.

## Act 2: on-sale day

On-sale day is where ticketing breaks. This is a rehearsal against the real production system: a thousand simulated fans, a hundred bots, and payment provider A switched off for the first forty-five seconds. Fans wait in a fair queue with signed passes, so nobody jumps the line; this fan waits their turn, is let in, and pays. When provider A fails, the dashboard flags it and payments move to provider B on their own; in our full production rehearsal, ninety-seven percent of the orders where Pay was pressed still went through. Bots get flagged; real fans don't. And when a fan buys through an influencer's link and code, the organiser's leaderboard moves within a second.

## Act 3: the fan's night

For the fan, the AI concierge turns a weekend for four into a cart, with real prices only. Friends buy together: each pays their own share from a link, and an unpaid seat goes back on sale at the deadline, never charged to anyone. Tickets are rotating codes, so a screenshot is worthless. Can't go? Resell inside EPS, at face value. The moment it sells, the old code is refused at the door and the buyer's new one is valid. No touts, no copies.

## Breadth: what makes organisers switch

Around that core: upgrades where you pay only the difference, partner shops behind an access code on the same capacity, signed webhooks, and a marketplace across organisers. And because the next ticket buyer may be an AI assistant, EPS speaks MCP: an assistant finds the event and hands the fan a cart in the organiser's own shop.

## How far it goes

Measured on one pod: the waiting room held three hundred requests a second with no errors. With provider A killed mid-run, all nine hundred and one orders were paid, none charged twice. We did not run a hundred thousand clients. Calculated from those numbers, Redis and Postgres are the first limits, and the safe queue clears a hundred thousand fans in about thirteen minutes.

## Close

Built in forty-eight hours, by one person and a team of AI agents, every step reviewed adversarially before it shipped. EPS: open to every organiser, fair to every fan.
