# Step 12: Scale proof

**Demo act:** Act 2 (the k6 numbers and autoscaling shown next to the live simulator) and the architecture close of the video; it carries the answer to "how does the platform survive 100,000 people in 10 minutes, with bots and failing payments". This step is protected in the build plan.
**Features:** I2 (Thin in depth, but it must exist and deploy), I3 (Real), R4 roll-up, G6 (Vision, roadmap only).
**Decisions:** R1 (Helm, autoscaling, CI), R2 (metrics), R3 (simulator), R4 (tests), O1, O2, O3 (the on-sale mechanisms being measured), and the "load story" rule in `architecture.md`.

## Why

The challenge asks how EPS survives a 100k-in-10-minutes on-sale. A live simulator (step 6) shows the mechanisms working, but an interviewer will ask "how many of those can one instance take, and how many do you need?". The answer must be measured, written down with its method and turned into simple maths, never a claim of a real 100k-client test (`competitors/festival-tech.md` §10: size the problem, rehearse, observe; load tests lie unless the method is honest). The roadmap page closes the scope story: what is next and what was cut on purpose.

## What Changes

- **Helm and autoscaling (I2, R1):** the umbrella chart finished for every Go service with resource requests and limits, probes, disruption budgets, pods spread over nodes, and horizontal autoscaling on CPU for the gateway and core API (requests per second is a known limit: it needs Prometheus Adapter); deployed by CI to the DOKS cluster.
- **Measured load tests (I3):** k6 scenarios for queue arrival, admitted checkout and payment failover, run as Jobs inside the cluster against a load-test namespace (never production) to get per-instance throughput, once with two core pods and once with the autoscaler on, with results and their method committed and shown unchanged.
- **Scaling maths and the scale page:** a public page that shows the measured numbers, the in-system simulator, and the maths from per-instance throughput to 100k fans in 10 minutes, each labelled measured, simulated or calculated.
- **Roadmap page:** a public page listing the Vision items (G6 refunds and cancellation) and, as context, the cut and out-of-scope items, with no links to screens that do not exist.
- **Test roll-up (R4):** a check that every scenario in every spec names a test that exists, and a roll-up of test counts and results shown on the scale page.
- **The bottleneck found:** the outbox relay's 7-day clean-up ran after every batch and scanned the outbox each time; it now runs once a minute per organiser.

## Capabilities

### New Capabilities
- `scale-proof`: the deployable chart and autoscaling, the measured load results and their method, the scaling maths and scale page, the roadmap page and the test roll-up.

### Modified Capabilities
None.

## Impact

- **deploy/helm/eps:** HPA behaviour and production values, topology spread, chart rules test, runbook.
- **load/:** k6 scripts, the in-cluster runner (`run.sh`, a load values file and a stand-in Postgres), committed results in `load/results/`.
- **services:** the outbox purge throttle; `loadkit` writes the organiser id.
- **apps/web:** `/scale` and `/roadmap` pages (RO and EN) reading a generated results file.
- **CI:** the spec coverage check and the chart rules on every PR (load tests are run by hand with `load/run.sh`, not by a workflow).
- **Dependencies:** none new (k6 runs as the `grafana/k6` image; no Prometheus Adapter).

## Status

**Done, 30 Nov 2026.** Merged as `3ac17b2` (PR #15), deployed to production.

**Built:**
- **Helm:** production autoscalers for gateway and core (2 to 4 pods each, CPU 60%, fast up and slow down), requests and limits, pods spread across nodes, the chart rules test `hpa.test.sh` in CI, and a runbook for raising the floor before an opening.
- **Load tests:** k6 scripts `queue.js`, `checkout.js` and `failover.js`, and `load/run.sh`. It installs the chart into a separate `eps-load` namespace with its own stand-in `postgres:18` and runs k6 as in-cluster Jobs. Production was never loaded. Results and method are in `load/results/`.
- **Pages:** `/scale` and `/roadmap` in RO and EN. Every figure on `/scale` is labelled Measured, Simulated or Calculated and comes from the generated `content/scale-results.json`.
- **Test roll-up:** `spec-coverage.ts` in CI. 722 scenarios: 709 name an automated test, 13 are manual only.
- **Bottleneck found and fixed:** the outbox relay purged 7-day-old rows after every batch, a full scan of about 335 ms at 1.5 times a second. It now purges once a minute per organiser.

**Measured** (one pod at production limits, stand-in Postgres with `synchronous_commit=off`, maxima are floors):

| Test | Result |
|---|---|
| Gateway | 300 req/s, p95 78 ms, 0 errors |
| Checkout | 6 orders/s within all limits; every order paid up to 12/s; 1,204 paid with 1,204 charges, none twice |
| Two core pods | did not double; the database limits |
| Failover | 901 paid (360 at A, 541 at B), none twice |
| Autoscaler | 1 to 3 pods within 30 s, all paid |

**Calculated for 100,000 fans in 10 minutes:**
- 333 orders/s at peak.
- Redis (10.6 CPUs against one) binds first.
- Postgres needs about 20 CPUs, more than the 8 assumed for one primary, so the safe admission dial is 133/s and the queue clears in about 13 minutes.

**Deviations:**
- No `autoscale.js`, `smoke.js`, squad-poll script, load workflow or Prometheus Adapter. Requests-per-second autoscaling is a known limit.
- No node drain: production shares the nodes, so the disruption budget is checked by config.

**Review fixes (`64bccd7`):**
- The queue time is held to the database's rate (it was 5 minutes, ignoring the page's own Postgres ceiling).
- The cost line says it covers pods only.
- The core CPU figure now matches the measurement.

**Known limits (prototype):** listed on PR #15, including:
- a brief dip to 1 pod on the first autoscaler deploy;
- early scale-out at 150m requests;
- noisy per-step pass/fail;
- coverage checks only that the named test file exists;
- no NetworkPolicy between `eps-load` and `eps-prod`.

**Checks:**
- Local: Go 473 tests, Vitest 442 plus the new cap test, Playwright 176 passed and 44 skipped, tsc, eslint, build, helm lint, `openspec validate --all --strict`.
- CI: 17 checks green on the PR head.
- Production deploy: green, HPAs at 2/2.
- Production Playwright on `/scale` and `/roadmap`: desktop and iPhone 13, RO and EN, all 200, no console errors, no horizontal scroll.
