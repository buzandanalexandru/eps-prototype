#!/usr/bin/env bash
# Step 12 chart rules (scale-proof "Gateway and core scale out under load"): production renders a
# CPU autoscaler for the gateway and the core (2 to 4 pods, 60% of requests) that scales up at once
# and down only after 5 minutes, one pod a minute; the Deployments leave replicas to it; both keep
# a disruption budget, probes and resource limits, and spread over nodes. Run by CI (helm job).
set -euo pipefail
cd "$(dirname "$0")"
fail() { echo "chart rule failed: $*" >&2; exit 1; }
for svc in gateway core; do
  out=$(helm template eps . -f values-production.yaml --show-only "charts/$svc/templates/$svc.yaml")
  hpa=$(awk '/^kind: HorizontalPodAutoscaler/{h=1} /^---/{h=0} h' <<<"$out")
  dep=$(awk '/^kind: Deployment/{d=1} /^---/{d=0} d' <<<"$out")
  [[ -n "$hpa" ]] || fail "$svc has no HPA in production"
  grep -q 'minReplicas: 2' <<<"$hpa" || fail "$svc minReplicas"
  grep -q 'maxReplicas: 4' <<<"$hpa" || fail "$svc maxReplicas"
  grep -q 'name: cpu' <<<"$hpa" && grep -q 'averageUtilization: 60' <<<"$hpa" || fail "$svc CPU target"
  awk '/scaleUp:/{u=1} /scaleDown:/{u=0} u' <<<"$hpa" | grep -q 'stabilizationWindowSeconds: 0' || fail "$svc scales up at once"
  awk '/scaleDown:/{d=1} d' <<<"$hpa" | grep -q 'stabilizationWindowSeconds: 300' || fail "$svc waits 5 minutes to scale down"
  awk '/scaleDown:/{d=1} d' <<<"$hpa" | grep -q 'type: Pods, value: 1, periodSeconds: 60' || fail "$svc removes one pod a minute"
  ! grep -q '^  replicas:' <<<"$dep" || fail "$svc Deployment sets replicas next to its HPA"
  grep -q 'kind: PodDisruptionBudget' <<<"$out" || fail "$svc has no disruption budget"
  grep -q 'path: /readyz' <<<"$dep" && grep -q 'path: /healthz' <<<"$dep" || fail "$svc probes"
  grep -q 'limits:' <<<"$dep" && grep -q 'requests:' <<<"$dep" || fail "$svc resources"
  grep -q 'topologyKey: kubernetes.io/hostname' <<<"$dep" || fail "$svc topology spread"
done
# Previews stay at one pod of each, without an autoscaler.
! helm template eps . -f values-preview.yaml | grep -q 'kind: HorizontalPodAutoscaler' || fail "preview has an HPA"
echo "chart rules: ok"
