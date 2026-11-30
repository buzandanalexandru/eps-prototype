# EPS: the next ticketing platform, open to every organiser

## What next-gen means here, and why

Today a NIBIRU ticket is a named PDF that cannot be passed on, the 2.5% fee appears only at checkout, on-sale day is a refresh race with no fair queue, groups cannot split a purchase, and Beach, Please! runs on a second stack. Next-gen means four things, all working in the prototype:

- **Open and white-label.** Any organiser signs up, builds a themed shop in a builder and sells under its own brand; NIBIRU is organiser #1, never hard-coded. Organisers' data is kept apart.
- **Fair and honest on-sale.** All-in prices from the first screen, a waiting room with signed passes, silent bot scoring, two payment providers with automatic failover.
- **Fan-first after purchase.** Squad buy (each friend pays their own share), rotating codes that make screenshots worthless, resale and transfer at face value inside EPS, upgrades, one wallet for the whole trip.
- **AI that drafts, never acts.** A copilot drafts events and shops for the organiser, a concierge suggests carts for the fan, and AI assistants reach the catalogue over MCP; a person always publishes and buys.

## The first 6 months

- **Months 1–2:** real payments behind the existing provider adapter (two Romanian acquirers, so failover stays real), refunds and chargebacks, invoicing; a security and GDPR review.
- **Months 3–4:** NIBIRU and Beach, Please! move onto one stack; the box office and door app go to the gates; Apple and Google Wallet passes; an e-money partner for the wallet.
- **Months 5–6:** partner channels such as eMAG as extra shops on the same capacity; the first outside organisers through self-service onboarding; the marketplace and MCP access opened to them.

## 100,000 people in 10 minutes, with bots and failing payments

Identity before demand (accounts and pre-registration), a pre-queue that shuffles everyone who arrives early, signed passes so nobody skips the line, an admission dial set from what checkout can pay, silent bot scoring with a one-time code only for risky buyers, stock sharded in Redis, two providers with failover, pods raised before the opening and a static fallback page. The numbers on `/scale`:

- **Measured** (k6, one pod): one gateway pod held 300 requests a second with no errors, a floor. In a failover run at 6 orders a second, provider A was killed mid-run: all 901 orders were paid, 541 via provider B, none charged twice.
- **Simulated** (in production): 1,000 clients with 10% bots and provider A down for 45 s; 97.3% of the orders where Pay was pressed were paid; 22 of 100 bots flagged, 0 real fans.
- **Calculated:** we did not run 100,000 clients. From the one-pod numbers the first limits are Redis (next: Redis Cluster) and Postgres (more than one 8-CPU primary is needed, so the safe queue clears 100,000 fans in about 13 minutes; next: a write queue). The load test also found and fixed a real bottleneck, the outbox purge.

## The team

Eight people for the first 6 months: a CTO who also owns architecture and security; three full-stack engineers (control plane, shop builder, fan apps); two backend engineers on the Go data plane, payments and reliability; a product designer; and a QA and DevOps engineer who owns load tests and releases. Each works with AI agents and adversarial review, as this prototype was built: 48 hours, one person, a team of agents.
