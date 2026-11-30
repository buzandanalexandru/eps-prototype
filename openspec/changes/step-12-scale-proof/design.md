# Design: step 12, scale proof

## Context

See `proposal.md` for why. Since step 0 there has been a Helm umbrella chart, `deploy/helm/eps`, with one sub-chart per Go service plus Redis. GitHub Actions deploys it to the DOKS cluster `eps-prototype-ams3`: two `s-2vcpu-4gb` nodes, in a pool that autoscales from 2 to 4 nodes. Earlier steps built the parts measured here:

- step 6: Prometheus metrics, the SSE aggregator and the simulator (R2, R3);
- step 5: the gateway's waiting room (O1);
- step 4: the payment state machine with failover (O3), and the stock in Redis (O2).

The owner's instruction for this step: a prototype not meant for release, so keep it lean and honest. Real measured numbers, the method written down, and simple maths to 100k.

## Goals / Non-Goals

**Goals:**
- Per-instance throughput numbers that someone else can reproduce from the repo.
- Maths that turns those numbers into pod counts for 100,000 fans in 10 minutes, with every assumption visible.
- A chart with autoscaling, disruption budgets, probes, resources and pod spreading.

**Non-Goals:**
- A real 100k-client test.
- Multi-region, Redis Cluster, Kafka or NATS, Argo CD, a Grafana stack (all named on the roadmap).
- Prometheus Adapter and a requests-per-second autoscaler. This is a known limit: CPU only.

## Decisions

### D1 · Autoscaling (R1), CPU only
- **Production:** `autoscaling/v2` HPAs for the gateway and the core.
  - 2 to 4 pods each, at 60% CPU of requests. The node pool tops out at 4 nodes.
  - Scale-up: no stabilisation, up to +100% or +4 pods per 15 s.
  - Scale-down: 300 s stabilisation, then at most −1 pod per 60 s.
- **Production requests:** 150m CPU for both. Memory is 96Mi for the core and 64Mi for the gateway.
- **Production limits:** 1 CPU and 256Mi. These are what one measured pod was given.
- **Previews:** one pod each, no HPA.
- **Every Deployment:**
  - topology spread over nodes (`ScheduleAnyway`);
  - a disruption budget (`maxUnavailable: 1`; with a floor of 2 this is minAvailable 1);
  - readiness on `/readyz` and liveness on `/healthz`.
- **Checks:** `deploy/helm/eps/hpa.test.sh` runs in CI.
- **Pre-scaling** before an opening is a runbook step in `deploy/helm/eps/README.md`: raise `minReplicas` by hand. The HPA alone reacts in 30 to 60 s.

### D2 · k6 scenarios, run inside the cluster
- **Where they run:**
  - The tests run in namespace `eps-load`, never production. `load/run.sh up` installs the chart there with `values-preview.yaml` plus `load/k8s/values-load.yaml`:
    - one pod of the service under test, with production's limits (1 CPU, 256Mi) and pool size (8);
    - no ingress, no simulator, no Prometheus.
  - Its own Postgres (`load/k8s/postgres.yaml`) stands in for Neon. It is empty, migrated by the script, and deleted with the namespace.
- **Test data:** `loadkit` makes the data: event, sale, guest tokens, proofs of work. It now also writes the organiser id, which is the provider merchant.
- **The k6 Job:**
  - k6 runs as a Job (`grafana/k6:1.4.2`). The pods under test are pinned to one node, and k6 and Postgres to the other.
  - The Job is deleted after each run.
  - The provider admin token comes from the namespace secret and is never printed.
- **Scenarios** (`load/`, sharing `lib.js`):
  - **`queue.js`:** joins and polls, one join per two polls, stepped by total requests a second. A step passes at p95 < 150 ms and errors < 1%.
  - **`checkout.js`:** hold, then details, then pay (hosted card at A), then approve on the provider's page, then read until paid. Stepped by orders a second. The provider latency knob is 0, so the core is what is measured. A step passes when each core call is under p95 300 ms, every order is paid, and the hold-to-paid time is under p95 5 s.
  - **`failover.js`:** a steady rate. At `AT` s provider A's `failure_rate` goes to 1. Requests are tagged before, switch (30 s) and after. Successful charges at A plus B must equal the paid orders.
- **The existing scripts:** `inventory.js` stays as step 5 left it. `queue.js` replaces the planned `queue-join.js`. Autoscaling is shown by one checkout run with the HPA switched on in `eps-load`, instead of a separate `autoscale.js`. The planned `smoke.js` and the squad-polling script (2.2a) are not built.

### D3 · How results are measured and recorded
- **Per-pod maximum:** the highest step whose thresholds all pass, provided every step below it passed too.
- **What each run writes:** `load/results/<date>-<scenario>[-<label>].json`, containing:
  - k6's summary, with per-step sub-metrics;
  - the setup: commit, image, chart, replicas, node size, limits, database setting, provider knobs;
  - the database's paid orders and double charges, before and after;
  - Redis commands and the CPU time of Redis and Postgres, read from their cgroups before and after;
  - CPU samples every 10 s.
- **The page's data:** `load/results/index.json` picks the results the page shows. `apps/web/scripts/scale-results.ts` builds `apps/web/content/scale-results.json` from them. A unit test fails if that file differs from a fresh build, so no number is typed by hand.
- **Database setting (found while measuring):**
  - With `synchronous_commit=on` on the node's local disk, Postgres waited on WALWrite and capped checkout at about 8 to 12 orders/s. That run is kept and shown as the database-bound case.
  - Neon commits over the network to its safekeepers, so the reference runs use `synchronous_commit=off` and say so.

### D4 · The scaling maths
`apps/web/src/lib/scale/maths.ts`, tested, with its inputs taken from the results file:
- **Orders:** 100,000 ÷ 600 s = 167/s on average, planned at ×2 = 333/s.
- **Core pods:** ceil(peak × core requests per order ÷ (per-pod max orders/s × requests per order × 0.6)).
- **Gateway pods:** polls (100,000 ÷ 10 s; the waiting room asks every 7 to 13 s) plus the opening burst (100,000 ÷ 30 s). Bots add 10%, at the gateway only. Pods = ceil(that ÷ (per-pod max × 0.6)).
- **Admission:** the dial is set to the core's safe rate. Clearing time = fans ÷ rate.
- **Shared limits:**
  - Redis commands per gateway request and per Redis CPU second, both measured, giving the Redis CPUs needed. One Redis runs on one CPU.
  - Paid orders per Postgres CPU second, measured, giving the Postgres CPUs needed. One primary is assumed to grow to 8 CPUs.
  - The first shared part past its ceiling binds; otherwise more pods are the answer.
- **Cost:** the pool's price ($24 a month per node, 2 to 4 nodes) and the nodes for the peak pods.

### D5 · The honest load story
Every number on `/scale` carries one label:
- **Measured:** k6, with the date, commit and setup of its result.
- **Simulated:** step 6's production rehearsal, recorded in `load/results/2026-11-28-rehearsal-production.json` from step 6's Status.
- **Calculated:** the maths.

A fixed sentence above the figures says: "We did not run 100,000 real clients; we measured one instance and calculated the rest."

### D6 · Roadmap page
`/roadmap` (RO and EN) reads one list, `apps/web/src/lib/scale/roadmap.ts`, with names and reasons in messages. It has four sections:
- **Next:** G6 refunds and cancellation first, then Redis Cluster, NATS or Kafka, real providers, and autoscaling on requests per second.
- **Cut on purpose:** B8, B9, D10, F9, G7, H4.
- **Out of scope:** J1 to J4.
- **Known limits (prototype):** short forms of what steps 9 to 12 recorded.

No item links to a screen.

### D7 · Test roll-up (R4)
- `apps/web/scripts/spec-coverage.ts` parses every `openspec/specs/*/spec.md` and the in-flight changes. It checks that each scenario's `Test:` parts name existing files (or a described manual check) and fails with a list of the gaps.
- `--write` stores the counts and the suite results in `apps/web/content/test-rollup.json`. The suite results come from the reporters' JSON (`vitest`, `playwright`, `go test -json`) of the last full local run.
- CI runs the check with `--check-rollup`, so a stale roll-up fails.
- `apps/web/tests/unit/spec-coverage.test.ts` covers the parser.

### D8 · The bottleneck the load test found
Under checkout load, `pg_stat_statements` showed the outbox relay's 7-day purge as Postgres's largest cost:
- It ran after every relayed batch, about 1.5 times a second.
- Each run scanned the whole outbox, because `relayed_at` has no index.
- Each run took about 335 ms and deleted nothing.

The relay now purges at most once a minute per organiser (`outbox.Relay.PurgeEvery`). That needs no migration. It is tested in `services/internal/outbox/relay_test.go`, and the reference runs use the image with this fix.

## Risks / Trade-offs

- **Per-pod numbers are small on 2-vCPU nodes shared with production.** They are what they are. The page shows the node size, and the maths scales with it.
- **The stand-in Postgres is not Neon.** It has no network round trip from Amsterdam to Frankfurt, and commits are asynchronous. The page names both, and production's latency per order is higher.
- **Load next to production.** Runs are short (2 to 3 minutes) and capped by pod limits, with k6 at 1.5 CPU. Node CPU was watched, and the Jobs and the namespace are deleted afterwards.

## Migration Plan

- Chart changes ship through CI's `helm upgrade`. In production the first upgrade hands replicas to the HPAs, which hold at least 2 pods. Roll back with `helm rollback eps <revision>`.
- `eps-load` is deleted after the runs (`load/run.sh down`).
