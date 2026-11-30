#!/usr/bin/env bash
# Step 12: runs the k6 scenarios inside the cluster against a load-test copy of the data plane in
# namespace eps-load (never production: the namespace is fixed and eps-prod is refused).
#
#   load/run.sh up [image tag]        namespace, Postgres (empty, migrated), secrets, the chart
#   load/run.sh kit queue|checkout N  a fresh kit (loadkit: event, sale, N guest tokens; tokens live
#                                     5 minutes, so make it right before a run)
#   load/run.sh run <scenario> [K=V]  one k6 Job (load/<scenario>.js), waits, writes
#                                     load/results/<date>-<scenario>[-<label>].json, deletes the Job
#   load/run.sh scale <deploy> <n>    sets the replicas of core or gateway (HPA is off in eps-load)
#   load/run.sh hpa core <min> <max>  turns the core's autoscaler on (CPU 60%); "hpa core off" removes it
#   load/run.sh down                  uninstalls the release and deletes the namespace
#
# Needs kubectl (on PATH), helm, go and jq. Pods under test are pinned to
# NODE_SUT and k6 and Postgres to NODE_DRIVER (both default to the cluster's two nodes), so k6 does
# not share a node with what it measures. LABEL=<text> names a result file; secrets are never printed.
set -euo pipefail
NS=eps-load
REL=eps-load
[[ "$NS" != "eps-prod" ]] || exit 1
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/.." && pwd)
k() { "${KUBECTL:-kubectl}" -n "$NS" "$@"; }
nodes() { "${KUBECTL:-kubectl}" get nodes -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}'; }
NODE_SUT=${NODE_SUT:-$(nodes | sed -n 2p)}
NODE_DRIVER=${NODE_DRIVER:-$(nodes | sed -n 1p)}
secret() { k get secret "$1" -o jsonpath="{.data.$2}" | base64 -d; }

forward() { # forward <service> <local port> <remote port>; leaves it running in the background
  k port-forward "svc/$1" "$2:$3" >/dev/null 2>&1 &
  echo $! >> "${TMPDIR:-/tmp}/eps-load-forwards"
  for _ in $(seq 1 50); do (exec 3<>"/dev/tcp/127.0.0.1/$2") 2>/dev/null && return 0; sleep 0.2; done
  echo "port-forward to $1 failed" >&2; return 1
}
unforward() { [[ -f "${TMPDIR:-/tmp}/eps-load-forwards" ]] && { xargs -r kill < "${TMPDIR:-/tmp}/eps-load-forwards" 2>/dev/null || true; }; rm -f "${TMPDIR:-/tmp}/eps-load-forwards"; return 0; }
trap unforward EXIT

pin() { # pin <kind/name> <node>
  k patch "$1" --type=merge -p "{\"spec\":{\"template\":{\"spec\":{\"nodeSelector\":{\"kubernetes.io/hostname\":\"$2\"}}}}}" >/dev/null
}

up() {
  local tag=${1:-$(git -C "$repo" rev-parse origin/main)}
  "${KUBECTL:-kubectl}" create namespace "$NS" --dry-run=client -o yaml | "${KUBECTL:-kubectl}" apply -f - >/dev/null
  "${KUBECTL:-kubectl}" label namespace "$NS" eps.dev/purpose=load-test --overwrite >/dev/null
  if ! k get secret eps-load-pg >/dev/null 2>&1; then
    k create secret generic eps-load-pg --from-literal=POSTGRES_PASSWORD="$(openssl rand -hex 24)" \
      --from-literal=LOGIN_PASSWORD="$(openssl rand -hex 24)" >/dev/null
  fi
  sed "s/NODE_DRIVER/$NODE_DRIVER/" "$here/k8s/postgres.yaml" | k apply -f - >/dev/null
  k rollout status deploy/eps-load-pg --timeout=180s
  forward eps-load-pg 15432 5432
  local pw login
  pw=$(secret eps-load-pg POSTGRES_PASSWORD); login=$(secret eps-load-pg LOGIN_PASSWORD)
  (cd "$repo/services" && DATABASE_URL="postgres://postgres:$pw@127.0.0.1:15432/postgres?sslmode=disable" go run ./cmd/migrate -control ../apps/web/db/migrations >/dev/null)
  (cd "$repo/services" && DATABASE_URL="postgres://postgres:$pw@127.0.0.1:15432/postgres?sslmode=disable" EPS_LOGIN_PASSWORD="$login" \
    go run ./cmd/migrate -login core -out /dev/null >/dev/null)
  k create secret generic eps-db --from-literal=DATABASE_URL="postgres://eps_core_login:$login@eps-load-pg:5432/postgres?sslmode=disable" \
    --dry-run=client -o yaml | k apply -f - >/dev/null
  "$repo/deploy/scripts/runtime-secret.sh" "$NS" # uses kubectl from PATH
  helm upgrade --install "$REL" "$repo/deploy/helm/eps" -n "$NS" \
    -f "$repo/deploy/helm/eps/values-preview.yaml" -f "$here/k8s/values-load.yaml" \
    --set global.image.tag="$tag" --wait --timeout 10m >/dev/null
  for d in core gateway worker psp-a psp-b; do pin "deploy/$REL-$d" "$NODE_SUT"; done
  pin "statefulset/$REL-redis" "$NODE_SUT"
  for d in core gateway worker psp-a psp-b; do k rollout status "deploy/$REL-$d" --timeout=180s >/dev/null; done
  k rollout status "statefulset/$REL-redis" --timeout=180s >/dev/null
  echo "eps-load is up at image $tag (under test on $NODE_SUT, k6 and Postgres on $NODE_DRIVER)"
}

kit() {
  local kind=$1 n=$2 out="${TMPDIR:-/tmp}/eps-load-kit.json"
  local args=(-n "$n" -capacity 1000000 -out "$out")
  # A queue run starts from an empty Redis: earlier runs' sales stay open with fans in line, and the
  # gateway's admitter and gauges work over every open sale, so each run would measure the last ones.
  if [[ $kind == queue ]]; then
    args+=(-queue -rate 60000)
    k exec "$REL-redis-0" -- sh -c 'redis-cli -a "$REDIS_PASSWORD" --no-auth-warning flushall' >/dev/null
  fi
  forward eps-load-pg 15432 5432
  forward "$REL-redis" 16379 6379
  local pw rpw cache
  pw=$(secret eps-load-pg POSTGRES_PASSWORD); rpw=$(secret eps-runtime REDIS_PASSWORD); cache=$(secret eps-runtime SNAPSHOT_CACHE_KEY)
  (cd "$repo/services" && EPS_ENV=dev CORE_TOKEN_ISSUERS=urn:eps:web:load SNAPSHOT_CACHE_KEY="$cache" \
    DATABASE_URL="postgres://postgres:$pw@127.0.0.1:15432/postgres?sslmode=disable" REDIS_URL="redis://:$rpw@127.0.0.1:16379/0" \
    go run ./cmd/loadkit "${args[@]}")
  # A ConfigMap holds at most 1 MiB: split the clients over parts of 1,000.
  k delete configmap -l eps.dev/k6-kit >/dev/null 2>&1 || true
  local parts total
  total=$(jq '.clients | length' "$out"); parts=$(( (total + 999) / 1000 ))
  for i in $(seq 0 $((parts - 1))); do
    jq -c --argjson i "$i" '.clients = .clients[($i * 1000):(($i + 1) * 1000)]' "$out" > "${out%.json}-$i.json"
    k create configmap "k6-kit-$i" --from-file="$i.json=${out%.json}-$i.json" >/dev/null
    k label configmap "k6-kit-$i" eps.dev/k6-kit=1 >/dev/null
    rm -f "${out%.json}-$i.json"
  done
  rm -f "$out"
  echo "kit: $total clients in $parts part(s)"
}

run() {
  local scenario=$1; shift
  local parts envs="" kits="" sources="" files=""
  parts=$(k get configmap -l eps.dev/k6-kit -o name | wc -l)
  [[ $parts -gt 0 ]] || { echo "no kit: run '$0 kit' first" >&2; exit 1; }
  for i in $(seq 0 $((parts - 1))); do
    files+="${files:+,}/kit/$i.json"
    sources+="              - configMap: { name: k6-kit-$i }"$'\n'
  done
  for kv in "$@"; do envs+="            - { name: ${kv%%=*}, value: \"${kv#*=}\" }"$'\n'; done
  k delete configmap k6-scripts >/dev/null 2>&1 || true
  k create configmap k6-scripts --from-file="$here/lib.js" --from-file="$here/$scenario.js" >/dev/null
  local job="k6-$scenario-$(date +%s)" before cbefore; before=$(db_stats); cbefore=$(counters)
  local started; started=$(date -u +%FT%TZ)
  cat <<EOF | k apply -f - >/dev/null
apiVersion: batch/v1
kind: Job
metadata: { name: $job, labels: { eps.dev/k6: "1" } }
spec:
  backoffLimit: 0
  ttlSecondsAfterFinished: 600
  template:
    metadata: { labels: { eps.dev/k6: "1" } }
    spec:
      restartPolicy: Never
      nodeSelector: { kubernetes.io/hostname: $NODE_DRIVER }
      containers:
        - name: k6
          image: grafana/k6:1.4.2
          args: ["run", "--quiet", "--no-color", "--log-format=raw", "/scripts/$scenario.js"]
          env:
            - { name: KIT, value: "$files" }
            - name: PSP_ADMIN_TOKEN
              valueFrom: { secretKeyRef: { name: eps-runtime, key: PSP_ADMIN_TOKEN } }
$envs          resources:
            requests: { cpu: 100m, memory: 256Mi }
            limits: { cpu: "1500m", memory: 1536Mi }
          volumeMounts: [{ name: scripts, mountPath: /scripts }, { name: kit, mountPath: /kit }]
      volumes:
        - { name: scripts, configMap: { name: k6-scripts } }
        - name: kit
          projected:
            sources:
$sources
EOF
  echo "job $job started"
  local t=0 st samples; samples=$(mktemp)
  while :; do
    (( t % 10 == 0 )) && sample "$t" >> "$samples"
    st=$(k get job "$job" -o jsonpath='{.status.succeeded}/{.status.failed}')
    [[ "$st" == "/" ]] || break
    t=$((t + 5)); sleep 5
    if (( t == 120 )) && k get pods -l "job-name=$job" -o jsonpath='{.items[0].status.phase}' | grep -q Pending; then
      echo "k6 pod not scheduled after 2 minutes" >&2; k delete job "$job" >/dev/null; exit 1
    fi
    (( t < 1200 )) || { echo "k6 job timed out" >&2; break; }
  done
  local log; log=$(mktemp)
  k logs "job/$job" > "$log" 2>&1 || true
  local summary extra
  summary=$(sed -n 's/^.*K6_SUMMARY //p' "$log" | tail -1)
  extra=$(sed -n 's/^.*K6_EXTRA //p' "$log" | tail -1)
  [[ -n "$summary" ]] || { echo "no summary; log:" >&2; tail -40 "$log" >&2; k delete job "$job" >/dev/null; exit 1; }
  local date out stats
  date=$(date -u +%F)
  sleep 20 # late webhooks settle before the database is read
  out="$here/results/$date-$scenario${LABEL:+-$LABEL}.json"
  stats=$(db_stats)
  jq -n --argjson k6 "$summary" --argjson extra "${extra:-null}" --argjson db "$stats" --argjson db_before "$before" \
    --argjson counters_before "$cbefore" --argjson counters_after "$(counters)" \
    --arg scenario "$scenario" --arg started "$started" --arg finished "$(date -u +%FT%TZ)" \
    --arg commit "$(git -C "$repo" rev-parse HEAD)" --arg image "$(k get deploy "$REL-core" -o jsonpath='{.spec.template.spec.containers[0].image}')" \
    --arg chart "$(helm -n "$NS" list -o json | jq -r '.[0].chart')" \
    --argjson core "$(k get deploy "$REL-core" -o jsonpath='{.spec.replicas}')" \
    --argjson gateway "$(k get deploy "$REL-gateway" -o jsonpath='{.spec.replicas}')" \
    --arg node "$("${KUBECTL:-kubectl}" get node "$NODE_SUT" -o jsonpath='{.metadata.labels.node\.kubernetes\.io/instance-type}')" \
    --arg sync "$(k exec deploy/eps-load-pg -- psql -U postgres -tAc 'show synchronous_commit' 2>/dev/null)" \
    --slurpfile samples "$samples" --arg params "$*" --arg events "$(grep -o 'K6_EVENT .*' "$log" | sed 's/K6_EVENT //' | head -5)" \
    '{scenario: $scenario, started: $started, finished: $finished, params: $params, events: $events,
      setup: {namespace: "eps-load", commit: $commit, image: $image, chart: $chart, replicas: {core: $core, gateway: $gateway},
        node: $node, limits: {core: "1 CPU, 256Mi", gateway: "1 CPU, 256Mi", redis: "1 CPU, 512Mi", k6: "1.5 CPU"},
        database: ("postgres:18 in the cluster (not Neon), 8 connections per core pod, synchronous_commit " + $sync), providers: "simulated A and B, latency 0"},
      k6: $k6, extra: $extra, db_before: $db_before, db: $db,
      counters: {before: $counters_before, after: $counters_after}, samples: $samples}' > "$out"
  grep -v -E '^K6_(SUMMARY|EXTRA) ' "$log" | head -8 || true
  rm -f "$log" "$samples"
  k delete job "$job" >/dev/null
  echo "result: ${out#$repo/}"
}

# Every 10 s during a run: CPU (millicores, summed over a Deployment's pods) of the pods under test and k6, Redis operations a
# second and the ready core and gateway pods, so a result shows which part ran out first and what
# the autoscaler did.
sample() {
  local top ops
  top=$(k top pods --no-headers 2>/dev/null | awk '{sub(/m$/,"",$2); n=$1; if (n ~ /-0$/) sub(/-0$/,"",n); else sub(/-[a-z0-9]+-[a-z0-9]+$/,"",n); c[n]+=$2} END {for (n in c) printf "%s\"%s\":%d", (i++?",":""), n, c[n]}')
  ops=$(k exec "$REL-redis-0" -- sh -c 'redis-cli -a "$REDIS_PASSWORD" --no-auth-warning info stats' 2>/dev/null | sed -n 's/^instantaneous_ops_per_sec:\([0-9]*\).*/\1/p')
  local rc rg
  rc=$(k get deploy "$REL-core" -o jsonpath='{.status.readyReplicas}'); rg=$(k get deploy "$REL-gateway" -o jsonpath='{.status.readyReplicas}')
  echo "{\"t\":$1,\"cpu_m\":{${top}},\"redis_ops\":${ops:-null},\"ready\":{\"core\":${rc:-0},\"gateway\":${rg:-0}}}"
}

# Counters read before and after a run: Redis commands processed, and the CPU time (cgroup,
# microseconds) used by Redis and Postgres, so a result gives Redis commands per request, Redis
# commands per CPU second and paid orders per Postgres CPU second.
counters() {
  local cmds rcpu pcpu
  cmds=$(k exec "$REL-redis-0" -- sh -c 'redis-cli -a "$REDIS_PASSWORD" --no-auth-warning info stats' 2>/dev/null | sed -n 's/^total_commands_processed:\([0-9]*\).*/\1/p')
  rcpu=$(k exec "$REL-redis-0" -- cat /sys/fs/cgroup/cpu.stat 2>/dev/null | awk '/^usage_usec/{print $2}')
  pcpu=$(k exec deploy/eps-load-pg -- cat /sys/fs/cgroup/cpu.stat 2>/dev/null | awk '/^usage_usec/{print $2}')
  echo "{\"redis_commands\":${cmds:-null},\"redis_cpu_usec\":${rcpu:-null},\"pg_cpu_usec\":${pcpu:-null}}"
}

# Orders paid, double charges and oversell, straight from the database after a run.
db_stats() {
  local q="select json_build_object(
    'orders_paid', (select count(*) from sales.orders where state in ('paid','issued')),
    'orders_with_two_successful_charges', (select count(*) from (select order_id from sales.payment_attempts where state = 'succeeded' group by order_id having count(*) > 1) x),
    'failovers', (select count(*) from sales.payment_attempts where failover_of is not null))"
  k exec deploy/eps-load-pg -- psql -U postgres -tAc "$q" 2>/dev/null || echo null
}

scale() { k scale "deploy/$REL-$1" --replicas="$2" >/dev/null; k rollout status "deploy/$REL-$1" --timeout=180s >/dev/null; echo "$1: $2 replica(s)"; }

hpa() {
  local svc=$1
  if [[ ${2:-} == off ]]; then
    helm upgrade "$REL" "$repo/deploy/helm/eps" -n "$NS" --reuse-values --set "$svc.autoscaling.enabled=false" --set "$svc.replicas=1" --wait >/dev/null
  else
    helm upgrade "$REL" "$repo/deploy/helm/eps" -n "$NS" --reuse-values --set "$svc.autoscaling.enabled=true" \
      --set "$svc.autoscaling.minReplicas=$2" --set "$svc.autoscaling.maxReplicas=$3" --set "$svc.autoscaling.targetCPU=60" --wait >/dev/null
  fi
  k get hpa 2>/dev/null || true
}

down() {
  helm uninstall "$REL" -n "$NS" >/dev/null 2>&1 || true
  "${KUBECTL:-kubectl}" delete namespace "$NS" --wait=false
}

cmd=${1:?usage: load/run.sh up|kit|run|scale|down}; shift
"$cmd" "$@"
