// Shared k6 helpers (step 12): the kit made by services/cmd/loadkit, stepped arrival rates, the
// checkout journey against the core and the simulated providers, and a compact JSON summary.
// Runs inside the cluster as a Job (load/run.sh); every address is an in-cluster Service.
import http from "k6/http";
import { sleep } from "k6";
import { SharedArray } from "k6/data";

// The kit may be split over several files (a ConfigMap holds at most 1 MiB): KIT=/kit/0.json,/kit/1.json
const kitFiles = (__ENV.KIT || "/kit/0.json").split(",");
export const clients = new SharedArray("clients", () => kitFiles.flatMap((f) => JSON.parse(open(f)).clients));
export const kit = new SharedArray("meta", () => {
  const k = JSON.parse(open(kitFiles[0]));
  delete k.clients;
  return [k];
})[0];

export const CORE = (__ENV.CORE || "http://eps-load-core").replace(/\/$/, "");
export const GW = (__ENV.GATEWAY || "http://eps-load-gateway").replace(/\/$/, "");
export const PSP = { a: __ENV.PSP_A || "http://eps-load-psp-a", b: __ENV.PSP_B || "http://eps-load-psp-b" };
const ADMIN = __ENV.PSP_ADMIN_TOKEN || "";
const RETURN_URL = __ENV.RETURN_URL || "https://eps-prototype.vercel.app/sim-return";

/** One constant-arrival-rate scenario per step, back to back; each step's metrics carry its tag. */
export function steppedScenarios(exec, rates, stepSeconds, vus, secondsPerIteration = 0.25) {
  const out = {};
  rates.forEach((rate, i) => {
    out[`step_${rate}`] = {
      executor: "constant-arrival-rate",
      exec,
      rate,
      timeUnit: "1s",
      duration: `${stepSeconds}s`,
      startTime: `${i * stepSeconds}s`,
      preAllocatedVUs: Math.min(vus, Math.max(20, Math.ceil(rate * secondsPerIteration * 2))),
      maxVUs: vus,
      gracefulStop: "5s",
      tags: { step: String(rate) },
    };
  });
  return out;
}

export const rates = (s, dflt) => (s || dflt).split(",").map(Number);

export function coreHeaders(c, extra) {
  return Object.assign({ Authorization: `Bearer ${c.token}`, "X-EPS-Session": c.session, "Content-Type": "application/json" }, extra || {});
}

let seq = 0;
const key = () => `k6-${__VU}-${++seq}-${Date.now().toString(36)}`;

/** Sets the merchant's knobs at one provider (the providers' admin API, in the cluster only). */
export function setKnobs(provider, knobs) {
  const r = http.put(`${PSP[provider]}/admin/knobs?merchant=${kit.organiserId}`, JSON.stringify(knobs), {
    headers: { Authorization: `Bearer ${ADMIN}`, "Content-Type": "application/json" },
    tags: { name: "admin" },
  });
  if (r.status !== 200) throw new Error(`knobs at ${provider}: ${r.status} ${r.body}`);
}

export function providerStats(provider) {
  const r = http.get(`${PSP[provider]}/admin/stats`, { headers: { Authorization: `Bearer ${ADMIN}` }, tags: { name: "admin" } });
  return r.status === 200 ? r.json() : {};
}

/**
 * One fan's checkout: hold, details, pay with a hosted card, approve on the provider's page, then
 * read the order until it is paid. Returns { ok, paid, requests, ms, failedAt }.
 */
export function checkout(c, tags) {
  const t0 = Date.now();
  let requests = 0;
  // Redirects are not followed: the provider's page answers 303 to the shop's return address.
  const call = (method, url, body, name, headers) => {
    requests++;
    return http.request(method, url, body, { headers: headers || coreHeaders(c), redirects: 0, tags: Object.assign({ name }, tags) });
  };
  const hold = call(
    "POST",
    `${CORE}/v1/shop/orders`,
    JSON.stringify({ eventId: kit.eventId, version: kit.version, locale: "en", items: [{ productId: kit.productId, qty: 1 }] }),
    "hold",
    coreHeaders(c, { "Idempotency-Key": key() }),
  );
  if (hold.status !== 201 && hold.status !== 200) return { ok: false, failedAt: `hold ${hold.status}`, requests, ms: Date.now() - t0 };
  const id = hold.json("id");
  const det = call("PUT", `${CORE}/v1/shop/orders/${id}/details`, JSON.stringify({ name: "Load test fan", email: `fan-${id.slice(0, 8)}@load.invalid`, answers: {} }), "details");
  if (det.status !== 200) return { ok: false, failedAt: `details ${det.status}`, requests, ms: Date.now() - t0 };
  const pay = call("POST", `${CORE}/v1/shop/orders/${id}/payments`, JSON.stringify({ method: "hosted_card", returnUrl: RETURN_URL }), "pay", coreHeaders(c, { "Idempotency-Key": key() }));
  if (pay.status !== 200 && pay.status !== 201) return { ok: false, failedAt: `pay ${pay.status}`, requests, ms: Date.now() - t0 };
  const action = pay.json("actionUrl") || "";
  const m = /\/(a|b)\/pay\/([^/?#]+)/.exec(action);
  if (m) {
    const page = call("POST", `${PSP[m[1]]}/${m[1]}/pay/${m[2]}`, { outcome: "approve" }, "provider_page", { "Content-Type": "application/x-www-form-urlencoded" });
    if (page.status >= 400) return { ok: false, failedAt: `provider page ${page.status}`, requests, ms: Date.now() - t0 };
  }
  for (let i = 0; i < 60; i++) {
    const o = call("GET", `${CORE}/v1/shop/orders/${id}`, null, "order");
    if (o.status === 200) {
      const st = o.json("state");
      if (st === "paid" || st === "issued") return { ok: true, paid: true, provider: m ? m[1] : "", requests, ms: Date.now() - t0 };
      if (st === "payment_failed" || st === "expired" || st === "cancelled") return { ok: false, failedAt: `state ${st}`, requests, ms: Date.now() - t0 };
    }
    sleep(0.5);
  }
  return { ok: false, failedAt: "not paid in 30 s", requests, ms: Date.now() - t0 };
}

/** k6's summary, cut to what the results file keeps, printed on one line for load/run.sh (teardown
 * facts are printed as a `K6_EXTRA {...}` line). */
export function compactSummary(data) {
  const metrics = {};
  for (const [name, m] of Object.entries(data.metrics)) {
    metrics[name] = { type: m.type, values: m.values };
    if (m.thresholds) metrics[name].thresholds = Object.fromEntries(Object.entries(m.thresholds).map(([k, v]) => [k, v.ok]));
  }
  const out = { duration_ms: data.state.testRunDurationMs, metrics };
  return { stdout: `K6_SUMMARY ${JSON.stringify(out)}\n` };
}
