// k6: queue arrival against ONE gateway pod (step 12, scale-proof "Gateway queue capacity"; also
// waiting-room "Opening spike"). Fans join the waiting room (with their session secret and a
// precomputed proof of work) and poll their status; one third of requests are joins, two thirds
// polls. The total request rate is stepped (STEPS, requests a second, STEP_SECONDS each); the
// gateway's per-pod maximum is the highest step whose p95 stays under 150 ms with errors under 1%.
//
// Run inside the cluster by load/run.sh (namespace eps-load, never production):
//   load/run.sh kit queue 6000 && load/run.sh run queue STEPS=500,1000,2000,3000 STEP_SECONDS=30
import http from "k6/http";
import { check, sleep } from "k6";
import { Rate, Trend } from "k6/metrics";
import exec from "k6/execution";
import { clients, kit, GW, steppedScenarios, rates, compactSummary } from "./lib.js";

const STEPS = rates(__ENV.STEPS, "500,1000,2000,3000");
const STEP_SECONDS = Number(__ENV.STEP_SECONDS || 30);
const JOIN_SHARE = Number(__ENV.JOIN_SHARE || 1 / 3);

const errors = new Rate("queue_errors");
const joinTime = new Trend("join_ms", true);
const statusTime = new Trend("status_ms", true);

const thresholds = {};
for (const r of STEPS) {
  thresholds[`http_req_duration{step:${r}}`] = ["p(95)<150"];
  thresholds[`http_reqs{step:${r}}`] = ["count>=0"]; // reported, not judged: the rate reached
  thresholds[`queue_errors{step:${r}}`] = ["rate<0.01"];
  thresholds[`join_ms{step:${r}}`] = ["p(95)<150"];
  thresholds[`status_ms{step:${r}}`] = ["p(95)<150"];
  thresholds[`dropped_iterations{scenario:step_${r}}`] = [`count<${Math.max(1, Math.round(r * STEP_SECONDS * 0.01))}`];
}

export const options = {
  scenarios: steppedScenarios("fan", STEPS, STEP_SECONDS, 2000),
  thresholds,
  summaryTrendStats: ["avg", "med", "p(90)", "p(95)", "p(99)", "max"],
  discardResponseBodies: false,
};

function headers(c, extra) {
  return Object.assign({ Authorization: `Bearer ${c.token}`, "X-EPS-Session": c.session, "Content-Type": "application/json", "X-EPS-Tab": "k6" }, extra || {});
}

// The kit's signing key is new to the gateway: wait until it verifies (it reads the keys the core
// publishes to Redis).
export function setup() {
  const c = clients[0];
  for (let i = 0; i < 60; i++) {
    const r = http.post(`${GW}/v1/queue/${kit.saleId}/join`, JSON.stringify({ pow: c.pow }), { headers: headers(c), tags: { name: "warmup" } });
    if (r.status === 200) return;
    sleep(0.5);
  }
  throw new Error("the gateway never accepted the kit's token");
}

const mine = [];
let shown = 0;
function note(res, what) {
  if (shown++ < 3) console.warn(`${what} answered ${res.status}: ${String(res.body).slice(0, 160)}`);
}

export function fan() {
  if (mine.length < 5 || Math.random() < JOIN_SHARE) {
    const c = clients[exec.scenario.iterationInTest % clients.length];
    const res = http.post(`${GW}/v1/queue/${kit.saleId}/join`, JSON.stringify({ pow: c.pow }), {
      headers: headers(c, { "X-EPS-Client-UA": "k6 load test (Mozilla/5.0)" }),
      tags: { name: "join" },
    });
    joinTime.add(res.timings.duration);
    const good = res.status === 200;
    errors.add(!good);
    if (!good) note(res, "join");
    check(res, { joined: () => good });
    if (good && res.json("queueToken")) mine.push({ c, qt: res.json("queueToken") });
    if (mine.length > 50) mine.shift();
    return;
  }
  const p = mine[Math.floor(Math.random() * mine.length)];
  const res = http.get(`${GW}/v1/queue/${kit.saleId}/status`, { headers: headers(p.c, { "X-EPS-Queue-Token": p.qt }), tags: { name: "status" } });
  statusTime.add(res.timings.duration);
  const good = res.status === 200;
  errors.add(!good);
  if (!good) note(res, "status");
  check(res, { status: () => good });
}

export function handleSummary(data) {
  return compactSummary(data);
}
