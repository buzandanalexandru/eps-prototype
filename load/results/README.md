# Load results (step 12): method and what was found

Raw k6 results, one JSON file per run. The `/scale` page shows only numbers built from these files: `apps/web/scripts/scale-results.ts` builds `apps/web/content/scale-results.json` from the runs listed in `index.json`. A unit test fails if that file differs from a fresh build.

**We did not run 100,000 real clients. We measured one instance and calculated the rest.**

## Method

- **Where the tests ran:**
  - In the cluster `eps-prototype-ams3`: two `s-2vcpu-4gb` nodes (1.9 allocatable CPUs each), shared with production, which was idle during the runs.
  - In namespace `eps-load`, made by `load/run.sh up` and deleted afterwards. The tests never touched production.
- **What `load/run.sh up` installs:**
  - The repo's chart with `values-preview.yaml` and `load/k8s/values-load.yaml`.
  - One gateway pod and one core pod with production's limits: 1 CPU, 256Mi, `GOMAXPROCS=1`, and 8 database connections per core pod.
  - Redis (1 CPU), the worker, and the simulated providers A and B.
- **Images:** the PR's images (`81258b5`). The two runs marked `1927be6` used `main`'s images, from before the outbox fix (below).
- **The database:**
  - The load test has its own `postgres:18` (`load/k8s/postgres.yaml`). It stands in for Neon: it starts empty, is migrated by the script, holds no production data, and is limited to 1.8 CPUs.
  - It runs with `synchronous_commit=off`. Neon commits over the network to its safekeepers. With commits waiting on the node's own disk, Postgres waited on its log and capped checkout at about 8 to 12 orders a second (`2026-11-30-checkout-fsync.json`).
  - It has no network round trip from Amsterdam to Frankfurt. Production's latency per order is therefore higher than here.
- **Where k6 and the pods ran:** k6 (`grafana/k6:1.4.2`) runs as a Job with up to 1.5 CPUs. The pods under test are pinned to one node, and k6 and Postgres to the other.
- **Test data:** `services/cmd/loadkit` makes it right before each run: an event with one large pool, a sale for the queue test, and guest tokens that live 5 minutes. Queue runs start from an empty Redis.
- **Steps:** load is stepped (`STEPS`, `STEP_SECONDS`). A step passes when every threshold tagged with it passes. The **per-pod maximum** is the highest step for which that step and every step below it passed, so it is a floor.
- **Recorded with each result:** the setup (commit, image, chart, replicas, node, limits, database, providers), the database's paid orders and double charges before and after, Redis commands, the CPU time of Redis and Postgres (cgroup), and CPU and ready pods every 10 s.

To reproduce, with a kubeconfig for the cluster:

```
load/run.sh up <image tag>
load/run.sh kit queue 4000    && load/run.sh run queue STEPS=300,400,500,600,700 STEP_SECONDS=20
load/run.sh kit checkout 1500 && load/run.sh run checkout STEPS=4,6,8,10,12 STEP_SECONDS=30
load/run.sh scale core 2      && load/run.sh kit checkout 1500 && LABEL=core-2 load/run.sh run checkout STEPS=4,6,8,10,12,16,20 STEP_SECONDS=30
load/run.sh scale core 1      && load/run.sh kit checkout 1500 && load/run.sh run failover RATE=6 AT=60 DURATION=150
load/run.sh hpa core 1 3      && load/run.sh kit checkout 1500 && LABEL=hpa load/run.sh run checkout STEPS=8,12 STEP_SECONDS=75
load/run.sh down
```

## Results (30 Nov 2026)

| File | What | Result |
|---|---|---|
| `2026-11-30-queue.json` | Waiting room, one gateway pod. Joins and polls (1:2), 20 s steps; pass at p95 < 150 ms and errors < 1% | 300 ✓, 400 ✗ (join p95 218 ms), 500 ✓, 600 and 700 ✗ (p95 over 1.4 s, gateway at about 0.6 CPU). **Per-pod maximum: 300 requests/s.** No errors at any step. 20.9 Redis commands per request; one Redis CPU ran 29,305 commands/s. |
| `2026-11-30-checkout.json` | Checkout, one core pod. Hold, details, hosted card at A, approve, read until paid; 30 s steps; each core call under p95 300 ms, all paid, hold-to-paid under p95 5 s | 4 ✓, 6 ✓, 8 ✗ (pay p95 547 ms), 10 ✓, 12 ✓. **Per-pod maximum: 6 orders/s.** Every order paid at every step: 1,204 paid, 1,204 successful charges, none paid twice. 5 core requests per order. 16.7 paid orders per Postgres CPU second. Core under 0.36 CPU. |
| `2026-11-30-checkout-core-2.json` | The same with two core pods | Steps 6 and 10 passed; 4, 8, 12, 16 and 20 missed the p95 limit. All 2,258 orders paid, reaching 19 orders/s at the 20 step. Not twice the one-pod rate: the database binds, not the core. |
| `2026-11-30-failover.json` | 6 orders/s for 150 s; A fails every charge from 60 s | All 901 orders paid: 360 at A, 541 at B. Successful charges at the providers: 901. None paid twice. Pay p95 506 ms before, 274 ms in the 30 s after the failure, 218 ms after. A failed 9 calls, then its breaker sent new payments to B. |
| `2026-11-30-checkout-hpa.json` | Checkout with the core's autoscaler on (1 to 3 pods, CPU 60%) | 1 core pod at the start, 2 after 20 s, 3 after 30 s. Every order paid. |
| `2026-11-30-checkout-fsync.json` | Checkout, one core pod, commits waiting on the disk (`main`'s image) | 8 ✓, then misses from 12. Postgres waited on WALWrite. |
| `2026-11-30-checkout-before-fix.json` | Checkout before the outbox fix (`main`'s image, `synchronous_commit=off`) | No step passed. `pg_stat_statements` showed the outbox purge as Postgres's largest cost (below). |
| `2026-11-30-failover-after-load.json` | Failover run right after the two-pod run, on a database already loaded | All 1,067 orders paid, 441 at A and 626 at B, charges equal. Pay p95 of 9 to 15 s, because the database was still busy. Kept for the record; the page shows the run on a fresh database. |
| `2026-11-30-pg-statements.json` | `pg_stat_statements` after the two-pod run | Single inserts (tickets, door counters, order history) took up to 0.9 s, about once a minute: write stalls of the stand-in. |
| `2026-11-28-rehearsal-production.json` | Step 6's production rehearsal (Simulated) | 1,000 clients, 2,072 tickets, 97.3% paid, 308 failovers, 22 of 100 bots flagged and 0 fans, 48.3 req/s average and 147 at the peak. |

## What was found

1. **The outbox purge** (fixed in this step). After every relayed batch, the relay deleted events older than 7 days. The filter has no index, so each run scanned the whole outbox: about 1.5 runs a second, 335 ms each, deleting nothing. It was Postgres's largest cost. It now runs once a minute per organiser, with no migration needed.
2. **The database binds checkout before the core does.**
   - A core pod stayed under 0.4 CPU, and a second pod did not double the paid rate.
   - An order costs about 340 SQL statements: hold, details, pay, webhook, status reads every 0.5 s, and the worker's issuing, roll-ups and outbox. Most are small writes in their own transactions.
   - In this setup that is about 15 paid orders per Postgres CPU second.
   - Next steps:
     - profile on Neon with `pg_stat_statements`;
     - batch the worker's writes;
     - serve order status from Redis while a fan waits;
     - remove the hot rows (`door_counters` takes one row lock per event per issued order).
3. **One gateway pod (1 CPU, `GOMAXPROCS=1`)** keeps the waiting room under p95 150 ms up to about 300 to 500 requests/s, with no errors even when it is past that. At 100,000 fans the shared Redis binds before the gateway pods do: about 21 commands per request, and one Redis runs on one CPU. Redis Cluster is the next step; the keys already carry hash tags.
4. **Latency varies from step to step.** The p95 spikes about once a minute come from the stand-in's write stalls and from production's pods on the same 2-vCPU nodes. That is why the per-pod maxima are floors: they count only the steps before the first miss.
