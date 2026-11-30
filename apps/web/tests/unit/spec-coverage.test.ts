// scale-proof "Missing test file": every scenario's Test line names a file that exists or a
// described manual check; a planted missing path fails and is listed.
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { check, gapsOf, goSuite, parseSpec, splitRefs } from "../../scripts/spec-coverage";

const root = path.resolve(__dirname, "../../../..");

const spec = (test: string) => `## ADDED Requirements

### Requirement: Something
The system SHALL do it.

#### Scenario: One
- **WHEN** a thing
- **THEN** it happens
- Test: ${test}
`;

describe("spec coverage", () => {
  it("passes on the real tree: every scenario names an existing test", () => {
    const { gaps, counts } = check(root);
    expect(gaps).toEqual([]);
    expect(counts.scenarios).toBeGreaterThan(600);
    expect(counts.automated + counts.manualOnly).toBe(counts.scenarios);
  });

  it("fails on a planted missing path and names the scenario and the path", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "spec-cov-"));
    mkdirSync(path.join(dir, "tests"), { recursive: true });
    writeFileSync(path.join(dir, "tests/real.test.ts"), "");
    const ok = parseSpec(spec("tests/real.test.ts"), "x/spec.md", dir);
    expect(gapsOf(ok)).toEqual([]);
    const missing = parseSpec(spec("tests/missing.test.ts, tests/real.test.ts (a note)"), "x/spec.md", dir);
    expect(gapsOf(missing)).toEqual([{ file: "x/spec.md", requirement: "Something", scenario: "One", problem: "missing file tests/missing.test.ts" }]);
    const none = parseSpec(spec("").replace("- Test: \n", ""), "x/spec.md", dir);
    expect(gapsOf(none)[0].problem).toBe("no Test: line");
  });

  it("accepts a described manual check and splits several tests outside parentheses", () => {
    const s = parseSpec(spec("manual check on the deployed preview (open the page, see it)"), "x/spec.md", root);
    expect(s[0].tests[0].kind).toBe("manual");
    expect(gapsOf(s)).toEqual([]);
    expect(splitRefs("a.go (x, y), b.ts")).toEqual(["a.go (x, y)", "b.ts"]);
  });

  it("counts go test results from go test -json", () => {
    const lines = ['{"Action":"pass","Test":"TestA"}', '{"Action":"fail","Test":"TestB"}', '{"Action":"skip","Test":"TestC"}', '{"Action":"pass","Package":"p"}'].join("\n");
    expect(goSuite(lines)).toEqual({ passed: 1, failed: 1, skipped: 1 });
  });
});
