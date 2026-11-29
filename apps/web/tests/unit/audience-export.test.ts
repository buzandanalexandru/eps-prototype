// Audience spec: the CSV export is safe to open in a spreadsheet (formula cells prefixed, quotes
// doubled, one header row) and holds exactly the buyers the core returned for the page (the
// consent filter, the owner-only scope and erasure are decided in the core:
// services/internal/growth/audience_test.go).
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

describe("audience CSV", () => {
  it("scenario Spreadsheet formula in a name: cells starting with = + - @ are prefixed so they never run", () => {
    for (const v of ["=HYPERLINK(\"http://x\")", "+1+1", "-2+3", "@SUM(A1)", "\tcmd", "\rcmd"]) {
      const c = csvCell(v);
      expect(c.replace(/^"/, "").startsWith("'")).toBe(true);
    }
    expect(csvCell("Ana")).toBe("Ana");
    expect(csvCell('Pop, "Ana"')).toBe('"Pop, ""Ana"""');
    expect(csvCell("line\nbreak")).toBe('"line\nbreak"');
    const csv = audienceCsv([buyer({ name: "=cmd|' /C calc'!A0" })]);
    expect(csv.split("\r\n")[1]).toContain("'=cmd");
  });

  it("scenario Default export: a header row and one row per buyer with the consent columns", () => {
    const csv = audienceCsv([buyer({}), buyer({ email: "b@example.test" }), buyer({ email: "c@example.test" })]);
    const lines = csv.trimEnd().split("\r\n");
    expect(lines).toHaveLength(4);
    expect(lines[0]).toBe(AUDIENCE_HEADER.join(","));
    expect(AUDIENCE_HEADER).toEqual(expect.arrayContaining(["marketing_consent", "consent_at", "consent_wording_ro", "consent_wording_en"]));
    expect(lines[1]).toBe("ana@example.test,Ana Pop,yes,2,1104.96,0.00,2026-07-02T10:00:00Z,yes,2026-07-02T09:59:00Z,Vreau noutăți,Send me news");
  });
});
