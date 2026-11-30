# Tasks

## 1. Chart and autoscaling (I2, R1)

- [x] 1.1 Gateway and core: production resources, `/readyz` and `/healthz` probes, disruption budgets (`maxUnavailable: 1`, with a floor of 2), topology spread for every Deployment; verify `helm lint`, `helm template` and `deploy/helm/eps/hpa.test.sh` pass (CI helm job)
- [x] 1.2 ~~Prometheus Adapter~~: not installed (owner: lean prototype). CPU-only autoscaling, with requests per second recorded as a known limit on `/roadmap` and in the chart README
- [x] 1.3 `autoscaling/v2` HPAs in production (gateway and core 2–4, CPU 60%, scale up at once, down after 300 s by one pod a minute); verify `hpa.test.sh` and one checkout run with the HPA on in `eps-load` (`load/results/*-checkout-hpa.json`, replicas sampled every 10 s)
- [x] 1.4 The node pool already autoscales 2–4 `s-2vcpu-4gb` (read from the DigitalOcean API, unchanged); pre-scaling runbook in `deploy/helm/eps/README.md`
- [x] 1.5 Fresh install into an empty namespace: `load/run.sh up` into `eps-load` (all pods ready). ~~Node drain during smoke.js~~: not done on the shared cluster (production runs on the same two nodes); the disruption budget is checked by `hpa.test.sh`

## 2. k6 scenarios and measurement (I3)

- [x] 2.1 Shared helper `load/lib.js` (kit in parts, stepped scenarios, the checkout journey, provider knobs and stats, compact summary). ~~`smoke.js` as a CI post-deploy step~~: not built (deploy already checks health and the pay host)
- [x] 2.2 `load/queue.js` (stepped joins and polls) and `load/checkout.js` (stepped hold, then pay, then paid), plus the in-cluster runner `load/run.sh` (namespace `eps-load`, own Postgres, k6 Job pinned away from the pods under test, Job deleted after each run)
- [ ] 2.2a ~~`load/squad-poll.js`~~: not built (lean scope); squad polling stays measured only by its unit tests
- [x] 2.3 `load/failover.js` (A to 100% failure mid-run; successful charges equal paid orders; p95 per phase). ~~`autoscale.js`~~: replaced by `load/run.sh hpa` and a checkout run
- [x] 2.4 ~~Manual GitHub Actions workflow~~: replaced by `load/run.sh` (up, kit, run, scale, hpa, down), run by hand with a kubeconfig
- [x] 2.5 Run the scenarios for real and commit the results to `load/results/` with their method (`load/results/README.md`) and `index.json`

## 3. Scale page and maths

- [x] 3.1 `apps/web/scripts/scale-results.ts` builds `apps/web/content/scale-results.json` from `load/results/`; verify `apps/web/tests/unit/scale-results.test.ts`
- [x] 3.2 The scaling maths (`apps/web/src/lib/scale/maths.ts`): orders per second, pods with 0.6 headroom, queue clearing time, binding shared limit (Redis and Postgres from measured per-CPU rates), bots on the gateway only; verify `apps/web/tests/unit/scale-maths.test.ts`
- [x] 3.3 `/scale` in RO and EN: method statement, Measured / Simulated / Calculated labels, setup and raw file per result, the step 6 production rehearsal, the maths with inputs, the binding limit, the scale-up path and cluster cost; verify `apps/web/tests/e2e/scale-page.spec.ts`

## 4. Roadmap page (G6 as vision)

- [x] 4.1 `/roadmap` in RO and EN from one list (`apps/web/src/lib/scale/roadmap.ts`): Next (G6 first, Redis Cluster, NATS or Kafka, real providers, requests-per-second autoscaling), Cut on purpose, Out of scope, Known limits (prototype); no screen links; verify `apps/web/tests/e2e/roadmap.spec.ts`

## 5. Test roll-up (R4)

- [x] 5.1 `apps/web/scripts/spec-coverage.ts` and `apps/web/tests/unit/spec-coverage.test.ts`: planted missing path fails, real tree passes
- [x] 5.2 Roll-up `apps/web/content/test-rollup.json` (scenario counts by kind plus suite results from the reporters' JSON of the last full local run); CI checks it is current (`--check-rollup`) and fails on any gap; shown on `/scale`
- [x] 5.3 No gaps in earlier steps' specs (the check is green on the tree)

## 6. Bottleneck found by the load test

- [x] 6.0 The outbox relay's 7-day purge ran after every batch and scanned the outbox each time (largest Postgres cost under checkout load, `pg_stat_statements`); now at most once a minute per organiser; verify `TestRelayPurgesOldRowsOncePerMinute`

## 7. Delivery loop (CLAUDE.md, as asked for this step)

- [x] 7.1 Local: Go (testcontainers), Vitest (Postgres), Playwright against `next start`, tsc, eslint, next build, helm lint and chart rules, actionlint, contract drift, `openspec validate --all --strict`
- [x] 7.2 PR `step-12-scale-proof` to `main` (#15); CI green on the final head (17 checks)
- [x] 7.3 Three reviewers (fixes in `64bccd7`), deployed e2e green, squash-merged as `3ac17b2`, production checked, archived
