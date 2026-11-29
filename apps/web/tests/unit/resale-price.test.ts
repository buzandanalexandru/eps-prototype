// Step 9: the live ticket's resale form reads the fan's price in major units (both decimal marks),
// and the payout preview is the price minus the published fee (the server enforces the cap).
import { describe, expect, it } from "vitest";
import { toMinor } from "@/components/tickets/ticket-resale";

describe("resale price input", () => {
  it("reads 280, 280,5 and 280.50 as minor units, and refuses anything else", () => {
    expect(toMinor("280")).toBe(28000);
    expect(toMinor("280,5")).toBe(28050);
    expect(toMinor(" 280.50 ")).toBe(28050);
    expect(Number.isNaN(toMinor("280.555"))).toBe(true);
    expect(Number.isNaN(toMinor("-1"))).toBe(true);
    expect(Number.isNaN(toMinor("abc"))).toBe(true);
  });
});
