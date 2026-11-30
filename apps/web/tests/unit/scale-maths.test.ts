// scale-proof "Scaling maths to 100k in 10 minutes": the spec's worked examples.
import { describe, expect, it } from "vitest";
import { scaleMaths, type MathsInput } from "@/lib/scale/maths";
import { maths, mathsInput, results } from "@/lib/scale/data";

const base: MathsInput = {
  fans: 100_000,
  windowSeconds: 600,
  peakFactor: 2,
  headroom: 0.6,
  pollSeconds: 10,
  joinBurstSeconds: 30,
  botShare: 0.1,
  core: { maxOrdersPerSecond: 120, requestsPerOrder: 6 },
  gateway: { maxRequestsPerSecond: 2000, redisOpsPerRequest: 10 },
  redis: { opsPerCpuSecond: 100_000 },
  database: { ordersPerCpuSecond: 100, maxCpus: 8 },
};

describe("scaling maths", () => {
  it("Pods needed: 120 orders/s per pod at 6 requests per order gives ceil(333 × 6 ÷ (720 × 0.6)) = 5 core pods", () => {
    const m = scaleMaths(base);
    expect(Math.round(m.averageOrdersPerSecond)).toBe(167);
    expect(Math.round(m.peakOrdersPerSecond)).toBe(333);
    expect(m.corePodCapacity).toBeCloseTo(720 * 0.6);
    expect(m.corePods).toBe(Math.ceil((333.333 * 6) / (720 * 0.6)));
    expect(m.corePods).toBe(5);
  });

  it("Queue clearing time: 300 fans a second clear 100,000 fans in about 6 minutes", () => {
    const m = scaleMaths({ ...base, admissionPerSecond: 300 });
    expect(m.admissionPerSecond).toBe(300);
    expect(Math.round(m.queueClearMinutes)).toBe(6);
  });

  it("the safe admission rate is capped by what the assumed largest Postgres can pay", () => {
    const m = scaleMaths({ ...base, database: { ordersPerCpuSecond: 10, maxCpus: 8 } });
    expect(m.databaseOrdersPerSecond).toBe(80);
    expect(m.admissionPerSecond).toBe(80);
    expect(m.databaseOver).toBe(true);
    expect(Math.round(m.queueClearMinutes)).toBe(21);
    const roomy = scaleMaths({ ...base, database: { ordersPerCpuSecond: 1000, maxCpus: 8 } });
    expect(roomy.databaseOver).toBe(false);
    expect(roomy.admissionPerSecond).toBe(Math.floor(roomy.corePods * 120 * 0.6));
  });

  it("bots add to the gateway's load only, and the gateway counts polls plus the opening burst", () => {
    const none = scaleMaths({ ...base, botShare: 0 });
    const some = scaleMaths(base);
    expect(none.gatewayRequestsPerSecond).toBeCloseTo(10_000 + 100_000 / 30);
    expect(some.gatewayRequestsPerSecond).toBeCloseTo(none.gatewayRequestsPerSecond / 0.9);
    expect(some.corePods).toBe(none.corePods);
    expect(some.gatewayPods).toBe(Math.ceil(some.gatewayRequestsPerSecond / 1200));
  });

  it("names the shared limit that binds first", () => {
    expect(scaleMaths(base).binding).toBe("redis"); // 14,815 req/s × 10 = 148k commands > one Redis CPU
    expect(scaleMaths({ ...base, redis: { opsPerCpuSecond: 1_000_000 } }).binding).toBe("pods");
    expect(scaleMaths({ ...base, redis: { opsPerCpuSecond: 1_000_000 }, database: { ordersPerCpuSecond: 10, maxCpus: 8 } }).binding).toBe("database");
  });

  it("the page's maths takes its inputs from the measured results", () => {
    const input = mathsInput();
    if (!input) {
      expect(maths()).toBeNull();
      return;
    }
    expect(input.core.maxOrdersPerSecond).toBe(results.checkout.maxPerPod);
    expect(input.core.requestsPerOrder).toBe(results.checkout.coreRequestsPerOrder);
    expect(input.gateway.maxRequestsPerSecond).toBe(results.gateway.maxPerPod);
    expect(input.gateway.redisOpsPerRequest).toBe(results.gateway.redisCommandsPerRequest);
    expect(maths()?.corePods).toBe(scaleMaths(input).corePods);
  });
});
