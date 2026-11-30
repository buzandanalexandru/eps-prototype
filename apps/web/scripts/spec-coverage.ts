// Spec coverage (step 12, scale-proof "Every scenario names an existing test", R4).
// Every scenario in openspec/specs/*/spec.md and in the in-flight changes must end with a
// `Test:` line naming a test file that exists in the repository, or a described manual check
// ("manual check on the deployed preview (...)"). Several tests are separated by commas; text in
// parentheses after a path is a note.
//
//   npx tsx apps/web/scripts/spec-coverage.ts            check, print the counts, fail on a gap
//     [--check-rollup]                                    also fail when the stored roll-up's counts differ
//   npx tsx apps/web/scripts/spec-coverage.ts --write    also write apps/web/content/test-rollup.json
//     [--vitest <vitest json report>] [--playwright <playwright json report>] [--go <go test -json output>]
//
// --write keeps the suite results already in the roll-up unless a report is given for that suite.
import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";

export type TestKind = "go" | "vitest" | "playwright" | "k6" | "script" | "manual";

export type Scenario = {
  file: string;
  requirement: string;
  name: string;
  tests: { ref: string; kind: TestKind; exists: boolean }[];
};

export type Gap = { file: string; requirement: string; scenario: string; problem: string };

export function kindOf(ref: string): TestKind {
  if (/^manual check\b/i.test(ref)) return "manual";
  if (ref.endsWith("_test.go")) return "go";
  if (/tests\/e2e\/.+\.spec\.ts$/.test(ref)) return "playwright";
  if (/tests\/unit\/.+\.test\.tsx?$/.test(ref)) return "vitest";
  if (/^load\/.+\.js$/.test(ref)) return "k6";
  return "script";
}

/** Splits a Test line on commas outside parentheses. */
export function splitRefs(line: string): string[] {
  const out: string[] = [];
  let depth = 0;
  let cur = "";
  for (const ch of line) {
    if (ch === "(") depth++;
    if (ch === ")") depth = Math.max(0, depth - 1);
    if (ch === "," && depth === 0) {
      out.push(cur.trim());
      cur = "";
      continue;
    }
    cur += ch;
  }
  if (cur.trim()) out.push(cur.trim());
  return out;
}

/** The file named by one part of a Test line: its first word, or null for a manual check. */
export function refPath(part: string): string | null {
  if (/^manual check\b/i.test(part)) return null;
  return part.split(/\s+/)[0].replace(/[`.;:]+$/, "").replace(/^`/, "");
}

export function parseSpec(text: string, file: string, root: string): Scenario[] {
  const out: Scenario[] = [];
  let requirement = "";
  let cur: Scenario | null = null;
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    const req = /^### Requirement:\s*(.+)$/.exec(line);
    if (req) {
      requirement = req[1];
      cur = null;
      continue;
    }
    const sc = /^#### Scenario:\s*(.+)$/.exec(line);
    if (sc) {
      cur = { file, requirement, name: sc[1], tests: [] };
      out.push(cur);
      continue;
    }
    if (/^#{1,3} /.test(line)) cur = null;
    const t = /^-?\s*Test:\s*(.+)$/.exec(line);
    if (t && cur) {
      for (const part of splitRefs(t[1])) {
        const p = refPath(part);
        cur.tests.push(p === null ? { ref: part, kind: "manual", exists: true } : { ref: p, kind: kindOf(p), exists: existsSync(path.join(root, p)) });
      }
    }
  }
  return out;
}

/** The spec files checked: the main specs and every in-flight change (archived ones are merged). */
export function specFiles(root: string): string[] {
  const files: string[] = [];
  const specs = path.join(root, "openspec/specs");
  for (const d of readdirSync(specs).sort()) {
    const f = path.join(specs, d, "spec.md");
    if (existsSync(f)) files.push(f);
  }
  const changes = path.join(root, "openspec/changes");
  const walk = (dir: string) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else if (e.name === "spec.md") files.push(p);
    }
  };
  for (const e of readdirSync(changes, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    if (e.isDirectory() && e.name !== "archive" && existsSync(path.join(changes, e.name, "specs"))) walk(path.join(changes, e.name, "specs"));
  }
  return files;
}

export function gapsOf(scenarios: Scenario[]): Gap[] {
  const gaps: Gap[] = [];
  for (const s of scenarios) {
    const where = { file: s.file, requirement: s.requirement, scenario: s.name };
    if (s.tests.length === 0) gaps.push({ ...where, problem: "no Test: line" });
    for (const t of s.tests) if (!t.exists) gaps.push({ ...where, problem: `missing file ${t.ref}` });
  }
  return gaps;
}

export type Counts = { specs: number; scenarios: number; automated: number; manualOnly: number; byKind: Record<TestKind, number> };

export function countsOf(files: string[], scenarios: Scenario[]): Counts {
  const byKind: Record<TestKind, number> = { go: 0, vitest: 0, playwright: 0, k6: 0, script: 0, manual: 0 };
  let automated = 0;
  for (const s of scenarios) {
    const kinds = new Set(s.tests.map((t) => t.kind));
    for (const k of kinds) byKind[k]++;
    if ([...kinds].some((k) => k !== "manual")) automated++;
  }
  return { specs: files.length, scenarios: scenarios.length, automated, manualOnly: scenarios.length - automated, byKind };
}

export function check(root: string) {
  const files = specFiles(root);
  const scenarios = files.flatMap((f) => parseSpec(readFileSync(f, "utf8"), path.relative(root, f), root));
  return { files, scenarios, gaps: gapsOf(scenarios), counts: countsOf(files, scenarios) };
}

// Suite results, read from the reporters' own files (never typed by hand).
export type Suite = { passed: number; failed: number; skipped: number };

export function vitestSuite(report: { numPassedTests: number; numFailedTests: number; numPendingTests?: number; numTodoTests?: number }): Suite {
  return { passed: report.numPassedTests, failed: report.numFailedTests, skipped: (report.numPendingTests ?? 0) + (report.numTodoTests ?? 0) };
}

export function playwrightSuite(report: { stats: { expected: number; unexpected: number; flaky: number; skipped: number } }): Suite {
  return { passed: report.stats.expected + report.stats.flaky, failed: report.stats.unexpected, skipped: report.stats.skipped };
}

/** Counts top-level and sub-tests from `go test -json` (one event per line). */
export function goSuite(jsonLines: string): Suite {
  const s: Suite = { passed: 0, failed: 0, skipped: 0 };
  for (const line of jsonLines.split("\n")) {
    if (!line.startsWith("{")) continue;
    let e: { Action?: string; Test?: string };
    try {
      e = JSON.parse(line);
    } catch {
      continue;
    }
    if (!e.Test) continue;
    if (e.Action === "pass") s.passed++;
    else if (e.Action === "fail") s.failed++;
    else if (e.Action === "skip") s.skipped++;
  }
  return s;
}

function arg(name: string): string | undefined {
  const i = process.argv.indexOf(name);
  return i > 0 ? process.argv[i + 1] : undefined;
}

function main() {
  const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../../..");
  const { gaps, counts } = check(root);
  console.log(
    `spec coverage: ${counts.specs} spec files, ${counts.scenarios} scenarios, ${counts.automated} with an automated test, ${counts.manualOnly} manual only`,
  );
  console.log(`  by kind: ${Object.entries(counts.byKind).map(([k, v]) => `${k} ${v}`).join(", ")}`);
  if (process.argv.includes("--write")) {
    const out = path.join(root, "apps/web/content/test-rollup.json");
    const prev = existsSync(out) ? JSON.parse(readFileSync(out, "utf8")) : { suites: {} };
    const suites = { ...prev.suites };
    const vt = arg("--vitest");
    const pw = arg("--playwright");
    const go = arg("--go");
    const at = new Date().toISOString().slice(0, 10);
    if (vt) suites.vitest = { ...vitestSuite(JSON.parse(readFileSync(vt, "utf8"))), at };
    if (pw) suites.playwright = { ...playwrightSuite(JSON.parse(readFileSync(pw, "utf8"))), at };
    if (go) suites.go = { ...goSuite(readFileSync(go, "utf8")), at };
    const { byKind, ...rest } = counts;
    writeFileSync(out, JSON.stringify({ ...rest, byKind, suites }, null, 2) + "\n");
    console.log(`wrote ${path.relative(root, out)}`);
  }
  if (process.argv.includes("--check-rollup")) {
    // The roll-up shown on /scale must match the specs as they are (CI fails a stale file).
    const file = path.join(root, "apps/web/content/test-rollup.json");
    const stored = existsSync(file) ? JSON.parse(readFileSync(file, "utf8")) : {};
    const keys = ["specs", "scenarios", "automated", "manualOnly"] as const;
    const stale = keys.filter((k) => stored[k] !== counts[k]);
    if (stale.length) {
      console.error(`apps/web/content/test-rollup.json is stale (${stale.join(", ")}): run with --write`);
      process.exit(1);
    }
  }
  if (gaps.length) {
    console.error(`\n${gaps.length} gap(s):`);
    for (const g of gaps) console.error(`- ${g.file} > ${g.requirement} > ${g.scenario}: ${g.problem}`);
    process.exit(1);
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === path.resolve(new URL(import.meta.url).pathname)) main();
