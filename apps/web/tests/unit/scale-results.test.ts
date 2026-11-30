// scale-proof "Numbers on the page come from results": content/scale-results.json is exactly what
// the builder makes from the raw k6 results in load/results/, and each cites its file and setup.
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { build } from "../../scripts/scale-results";

const root = path.resolve(__dirname, "../../../..");
const stored = JSON.parse(readFileSync(path.join(root, "apps/web/content/scale-results.json"), "utf8"));

describe("scale results", () => {
  it("the page's file equals a fresh build from the raw results", () => {
    expect(stored).toEqual(JSON.parse(JSON.stringify(build(root))));
  });

  it("every result cites a raw file that exists, with its date and setup", () => {
    for (const key of ["gateway", "checkout", "checkoutTwoPods", "databaseDisk", "failover"] as const) {
      const r = stored[key];
      expect(existsSync(path.join(root, "load/results", r.file)), r.file).toBe(true);
      expect(r.date).toMatch(/^\d{4}-\d{2}-\d{2}$/);
      expect(r.commit).toMatch(/^[0-9a-f]{7}$/);
      expect(r.node).toBeTruthy();
      expect(r.replicas.core).toBeGreaterThan(0);
      expect(r.database).toMatch(/postgres/i);
    }
    expect(existsSync(path.join(root, "load/results", stored.rehearsal.file))).toBe(true);
  });

  it("a per-pod maximum is a step that passed, with every step below it passing", () => {
    for (const key of ["gateway", "checkout", "checkoutTwoPods"] as const) {
      const r = stored[key];
      if (r.maxPerPod == null) continue;
      for (const s of r.steps) if (s.rate <= r.maxPerPod) expect(s.passed, `${key} ${s.rate}`).toBe(true);
    }
  });

  it("the failover run charged nobody twice: successful charges equal paid orders", () => {
    expect(stored.failover.doubleCharges).toBe(0);
    expect(stored.failover.chargesSucceeded).toBe(stored.failover.ordersPaid);
  });

  it("the rehearsal numbers are the production run's (step 6)", () => {
    const raw = JSON.parse(readFileSync(path.join(root, "load/results", stored.rehearsal.file), "utf8"));
    expect(raw.label).toBe("simulated");
    expect([raw.clients, raw.ticketsSold, raw.failovers, raw.botsFlagged, raw.fansFlagged]).toEqual([1000, 2072, 308, 22, 0]);
  });
});
