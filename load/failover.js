// k6: payment failover under load (step 12, scale-proof "Provider A fails mid-run"). A steady
// RATE orders a second go through the full checkout against one core pod; AT seconds in,
// simulated provider A starts failing every charge (failure_rate 1). New payments must move to
// provider B, every order still be paid, and the providers' successful charges must equal the
// paid orders (nobody charged twice). Requests are tagged by phase: before, switch (the first 30 s
// after the failure) and after. Simulated providers only.
//
//   load/run.sh kit checkout 1500 && load/run.sh run failover RATE=40 AT=60 DURATION=180
import http from "k6/http";
import { Counter, Rate, Trend } from "k6/metrics";
import exec from "k6/execution";
import { clients, kit, CORE, checkout, setKnobs, providerStats, compactSummary } from "./lib.js";

const RATE = Number(__ENV.RATE || 40);
const AT = Number(__ENV.AT || 60);
const DURATION = Number(__ENV.DURATION || 180);

const orderOk = new Rate("order_ok");
const orderMs = new Trend("order_ms", true);
const paid = new Counter("orders_paid");
const paidAt = { a: new Counter("orders_paid_a"), b: new Counter("orders_paid_b") };

const thresholds = { order_ok: ["rate>0.99"] };
for (const ph of ["before", "switch", "after"]) {
  thresholds[`http_req_duration{phase:${ph},name:pay}`] = ["p(95)<1000"];
  thresholds[`order_ms{phase:${ph}}`] = ["p(95)<10000"];
  thresholds[`order_ok{phase:${ph}}`] = ["rate>0.99"];
}

export const options = {
  scenarios: {
    fans: { executor: "constant-arrival-rate", exec: "fan", rate: RATE, timeUnit: "1s", duration: `${DURATION}s`, preAllocatedVUs: 100, maxVUs: 1000, gracefulStop: "40s" },
    outage: { executor: "shared-iterations", exec: "failA", vus: 1, iterations: 1, startTime: `${AT}s` },
  },
  thresholds,
  summaryTrendStats: ["avg", "med", "p(90)", "p(95)", "p(99)", "max"],
};

export function setup() {
  for (let i = 0; i < 40; i++) {
    if (http.get(`${CORE}/v1/whoami`, { headers: { Authorization: `Bearer ${clients[0].token}` } }).status === 200) break;
  }
  setKnobs("a", { latency_ms: 0, latency_jitter_ms: 0 });
  setKnobs("b", { latency_ms: 0, latency_jitter_ms: 0 });
  return { a: providerStats("a"), b: providerStats("b") };
}

function phase() {
  const s = exec.instance.currentTestRunDuration / 1000;
  if (s < AT) return "before";
  if (s < AT + 30) return "switch";
  return "after";
}

export function failA() {
  setKnobs("a", { latency_ms: 0, latency_jitter_ms: 0, failure_rate: 1 });
  console.log(`K6_EVENT provider A failing from ${(exec.instance.currentTestRunDuration / 1000).toFixed(1)} s`);
}

let shown = 0;

export function fan() {
  const ph = phase();
  const c = clients[exec.scenario.iterationInTest % clients.length];
  const r = checkout(c, { phase: ph });
  orderOk.add(r.ok, { phase: ph });
  orderMs.add(r.ms, { phase: ph });
  if (r.ok) {
    paid.add(1);
    if (r.provider) paidAt[r.provider].add(1, { phase: ph });
  } else if (shown++ < 5) console.warn(`order failed at ${r.failedAt} (${ph})`);
}

export function teardown(before) {
  const after = { a: providerStats("a"), b: providerStats("b") };
  const d = (p, k) => (after[p][k] || 0) - (before[p][k] || 0);
  console.log(
    `K6_EXTRA ${JSON.stringify({
      charges_succeeded: { a: d("a", "charges_succeeded"), b: d("b", "charges_succeeded") },
      charges_created: { a: d("a", "charges_created"), b: d("b", "charges_created") },
      failures_at_a: d("a", "failures"),
    })}`,
  );
  setKnobs("a", {});
  setKnobs("b", {});
}

export function handleSummary(data) {
  return compactSummary(data);
}
