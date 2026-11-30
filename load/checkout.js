// k6: admitted checkout against ONE core pod (step 12, scale-proof "Checkout capacity"). Each
// iteration is one fan already admitted: hold one ticket, answer the checkout, pay with a hosted
// card at simulated provider A, approve on the provider's page, then read the order until it is
// paid (every 0.5 s). Orders a second are stepped (STEPS, STEP_SECONDS each); the core's per-pod
// maximum is the highest step whose core requests stay under p95 300 ms with errors under 1% and
// every order paid. The providers answer at once (latency knob 0), so the core is what is measured.
// Simulated providers only: no real payment is ever made.
//
//   load/run.sh kit checkout 1500 && load/run.sh run checkout STEPS=20,40,80,120 STEP_SECONDS=30
import http from "k6/http";
import { Counter, Rate, Trend } from "k6/metrics";
import exec from "k6/execution";
import { clients, kit, CORE, steppedScenarios, rates, checkout, setKnobs, providerStats, compactSummary } from "./lib.js";

const STEPS = rates(__ENV.STEPS, "20,40,80,120");
const STEP_SECONDS = Number(__ENV.STEP_SECONDS || 30);

const orderOk = new Rate("order_ok");
const orderMs = new Trend("order_ms", true);
const perOrder = new Trend("requests_per_order");
const paid = new Counter("orders_paid");
const failed = new Counter("orders_failed");

const thresholds = {};
for (const r of STEPS) {
  thresholds[`http_req_duration{step:${r},name:hold}`] = ["p(95)<300"];
  thresholds[`http_req_duration{step:${r},name:pay}`] = ["p(95)<300"];
  thresholds[`http_req_duration{step:${r},name:order}`] = ["p(95)<300"];
  thresholds[`http_req_duration{step:${r},name:details}`] = ["p(95)<300"];
  thresholds[`order_ok{step:${r}}`] = ["rate>0.99"];
  thresholds[`orders_paid{step:${r}}`] = ["count>=0"]; // reported, not judged: the rate reached
  thresholds[`requests_per_order{step:${r}}`] = ["avg>=0"];
  thresholds[`order_ms{step:${r}}`] = ["p(95)<5000"];
  thresholds[`dropped_iterations{scenario:step_${r}}`] = [`count<${Math.max(1, Math.round(r * STEP_SECONDS * 0.01))}`];
}

export const options = {
  scenarios: steppedScenarios("fan", STEPS, STEP_SECONDS, 1500, 3),
  thresholds,
  summaryTrendStats: ["avg", "med", "p(90)", "p(95)", "p(99)", "max"],
};

export function setup() {
  // The kit's signing key is new to the core: one call first lets it load the key.
  for (let i = 0; i < 40; i++) {
    if (http.get(`${CORE}/v1/whoami`, { headers: { Authorization: `Bearer ${clients[0].token}` } }).status === 200) break;
  }
  setKnobs("a", { latency_ms: 0, latency_jitter_ms: 0 });
  setKnobs("b", { latency_ms: 0, latency_jitter_ms: 0 });
  return { a: providerStats("a"), b: providerStats("b") };
}

let shown = 0;

export function fan() {
  const c = clients[exec.scenario.iterationInTest % clients.length];
  const r = checkout(c, {});
  orderOk.add(r.ok);
  orderMs.add(r.ms);
  perOrder.add(r.requests);
  if (r.ok) paid.add(1);
  else {
    failed.add(1);
    if (shown++ < 3) console.warn(`order failed at ${r.failedAt}`);
  }
}

export function teardown(before) {
  const after = { a: providerStats("a"), b: providerStats("b") };
  const d = (p, k) => (after[p][k] || 0) - (before[p][k] || 0);
  const avail = http.get(`${CORE}/v1/public/events/${kit.eventId}/availability`);
  const inst = avail.status === 200 ? (avail.json("instances") || []).find((x) => x.instanceId === kit.poolId) : null;
  console.log(
    `K6_EXTRA ${JSON.stringify({
      charges_succeeded: { a: d("a", "charges_succeeded"), b: d("b", "charges_succeeded") },
      charges_created: { a: d("a", "charges_created"), b: d("b", "charges_created") },
      pool_remaining: inst ? inst.remaining : null,
      capacity: kit.capacity,
    })}`,
  );
  setKnobs("a", {});
  setKnobs("b", {});
}

export function handleSummary(data) {
  return compactSummary(data);
}
