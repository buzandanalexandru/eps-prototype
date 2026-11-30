# EPS data plane chart

One umbrella chart (R1) with a sub-chart per Go service (gateway, core, worker, fake providers A and B, simulator) plus Redis and an environment Prometheus. CI installs it: `preview.yml` per pull request (one pod of each, `values-preview.yaml`), `deploy.yml` on `main` into `eps-prod` (`values-production.yaml`).

## Autoscaling (step 12)

- Production: the gateway and the core each run 2 to 4 pods under a CPU autoscaler (60% of requests). Scale-up is immediate (up to +4 pods or +100% per 15 s); scale-down waits 5 minutes, then removes one pod a minute, so a short dip during a sale removes nothing.
- Every Deployment has a disruption budget (`maxUnavailable: 1`), readiness on `/readyz`, liveness on `/healthz`, requests and limits, and spreads its pods over nodes.
- The DOKS node pool autoscales from 2 to 4 `s-2vcpu-4gb` nodes, so pods that do not fit make a node.
- `deploy/helm/eps/hpa.test.sh` checks these rules in CI.
- Known limit: the autoscaler reads CPU only. Scaling on requests per second needs Prometheus Adapter, which is not installed.

## Before a big opening (runbook)

The autoscaler reacts in 30 to 60 seconds, and a new node takes a few minutes. Both are too slow for the first second of an on-sale, so scale up by hand before the opening:

1. About 15 minutes before the opening, raise the floor. For example:
   `helm upgrade eps deploy/helm/eps -n eps-prod --reuse-values --set gateway.autoscaling.minReplicas=4 --set core.autoscaling.minReplicas=4`
2. Check that the pods are ready: `kubectl -n eps-prod get hpa,pods`.
3. About 30 minutes after the queue has emptied, restore the defaults by re-running the deploy workflow, or set `minReplicas=2` again.

Pod counts for a given crowd come from the maths on `/scale`, which is built from the measured results in `load/results/`.

## Load tests

`load/run.sh` installs this chart into the namespace `eps-load`, with `load/k8s/values-load.yaml` and its own Postgres. It runs the k6 scenarios as Jobs inside the cluster and then deletes them. It never touches production. Method and results are in `load/README.md`.
