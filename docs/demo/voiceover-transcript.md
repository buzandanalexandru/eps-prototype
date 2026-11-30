# EPS demo voiceover: transcript for recording

Read each block at its start time. The free-voice draft (`eps-voiceover-draft.mp3`) places each block the same way. The script is about 410 words (~3 min spoken), so each act leaves room for pauses while the screen shows the action.

## 0:00–0:20 · Hook

Today a NIBIRU ticket is a named PDF. You can't pass it to a friend, the touts sell copies, and on-sale day is a refresh race. Here is what the same night looks like on EPS, a platform any organiser can open, with NIBIRU as organiser number one.

## 0:20–1:05 · Act 1: an organiser sets up a festival with AI

An organiser writes one sentence. Claude drafts the event, the ticket tiers, the price ladder and a themed shop, but only as a draft. Nothing goes live until a person checks it. One tweak in the builder, publish, and the shop is live, in Romanian and English. Every price is the final price, so no fee appears at checkout.

## 1:05–2:20 · Act 2: on-sale day

On-sale day is where tickets usually break. This is a rehearsal against the real system: a thousand simulated fans, a hundred bots, and halfway through we switch off the main payment provider. Fans wait in a fair queue with signed passes, so nobody can jump the line. When the provider fails, payments move to the backup on their own, and ninety-seven percent of orders still go through. Bots get flagged; real fans don't. And the organiser sees every sale live, down to which influencer brought it.

## 2:20–3:35 · Act 3: the fan's night

For the fan, the AI concierge turns "a weekend for four" into a cart, using real prices only. Friends buy together, and each pays their own share: if someone doesn't pay by the deadline, their seat goes back on sale and nobody gets charged for it. Tickets are rotating codes, so a screenshot is worthless. And if you can't go, you resell inside EPS at face value. The moment it sells, your old code dies at the door and the buyer gets a new one. No touts, no copies.

## 3:35–4:25 · Breadth: what makes organisers switch

Around that core: upgrades, a lottery anyone can verify, partner shops on the same capacity, the organiser's own audience, webhooks, and a marketplace across organisers. And because the next ticket buyer may be an AI assistant, EPS speaks MCP. Claude or ChatGPT can find an event and hand the fan a cart in the organiser's own shop.

## 4:25–5:00 · How it's built, and what's next

Under the hood, a Go data plane on Kubernetes handles the rush, and everything stays in the EU. Load tests measured thousands of requests a second per instance, which puts a hundred-thousand-fan on-sale within a handful of nodes. Built in forty-eight hours, by one person and a team of AI agents, with every step reviewed adversarially before it shipped. EPS: open to every organiser, fair to every fan.
