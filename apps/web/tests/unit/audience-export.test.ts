// Audience spec: the CSV export is safe to open in a spreadsheet (every cell quoted, quotes doubled,
// formula starts neutralised at the cell's start and after every comma or semicolon, one header row)
// and holds exactly the buyers the core returned for the part (the consent filter, the owner-only
// scope and erasure are decided in the core: services/internal/growth/audience_test.go).
import { describe, expect, it } from "vitest";
import { AUDIENCE_HEADER, audienceCsv, csvCell } from "@/lib/growth/csv";
import type { Buyer } from "@/lib/growth/types";

const buyer = (over: Partial<Buyer>): Buyer => ({
  email: "ana@example.test",
  name: "Ana Pop",
  account: true,
  orders: 2,
  spentRonMinor: 110496,
  spentEurMinor: 0,
  lastOrderAt: "2026-07-02T10:00:00Z",
  marketing: true,
  consentAt: "2026-07-02T09:59:00Z",
  consentText: { ro: "Vreau noutăți", en: "Send me news" },
  ...over,
});

const Q = '"';

describe("audience CSV", () => {
  it("scenario Spreadsheet formula in a name: formula starts are prefixed so they never run", () => {
    for (const v of ["=HYPERLINK(1)", "+1+1", "-2+3", "@SUM(A1)", "\tcmd", "\rcmd"]) {
      expect(csvCell(v).startsWith(Q + "'")).toBe(true);
    }
    expect(csvCell("Ana")).toBe(Q + "Ana" + Q);
    expect(csvCell("Pop, " + Q + "Ana" + Q)).toBe(Q + "Pop, " + Q + Q + "Ana" + Q + Q + Q);
    expect(csvCell("line\nbreak")).toBe(Q + "line\nbreak" + Q);
    // A segment after a comma or a semicolon (a Romanian Excel splits on ";") is neutralised too.
    expect(csvCell("Ana;=1+1")).toBe(Q + "Ana;'=1+1" + Q);
    expect(csvCell("Pop, @SUM(A1)")).toBe(Q + "Pop, '@SUM(A1)" + Q);
    const csv = audienceCsv([buyer({ name: "=cmd|' /C calc'!A0" })]);
    expect(csv.split("\r\n")[1]).toContain(Q + "'=cmd");
  });

  it("scenario Default export: a header row and one row per buyer with the consent columns", () => {
    const csv = audienceCsv([buyer({}), buyer({ email: "b@example.test" }), buyer({ email: "c@example.test" })]);
    const lines = csv.trimEnd().split("\r\n");
    expect(lines).toHaveLength(4);
    expect(lines[0]).toBe(AUDIENCE_HEADER.map((h) => Q + h + Q).join(","));
    expect(AUDIENCE_HEADER).toEqual(expect.arrayContaining(["marketing_consent", "consent_at", "consent_wording_ro", "consent_wording_en"]));
    const cells = ["ana@example.test", "Ana Pop", "yes", "2", "1104.96", "0.00", "2026-07-02T10:00:00Z", "yes", "2026-07-02T09:59:00Z", "Vreau noutăți", "Send me news"];
    expect(lines[1]).toBe(cells.map((c) => Q + c + Q).join(","));
  });
});
