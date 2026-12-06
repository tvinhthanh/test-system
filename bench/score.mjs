// Scoring for B01 (docs/test-benchmark-plan.md §3): one URL-check report per
// bench page, matched against bench/site/defects.jsonl. Shared by run.mjs
// (through ATP's API) and direct.mjs (the checker's code, no ATP).
import { execSync } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";

export const defects = readFileSync(new URL("./site/defects.jsonl", import.meta.url), "utf8")
  .trim()
  .split("\n")
  .map((l) => JSON.parse(l));

// The bench site is plain HTTP on a private network: the https check can only
// say so, which is not a defect of the page. Skipped, and the report says it.
export const SKIPPED_CHECKS = ["https"];

const ruleHits = (rule, check, line) =>
  rule.check === check.key && (rule.status ? rule.status.includes(check.status) : line != null && new RegExp(rule.re).test(line));

/** What a report claims is wrong: one finding per detail line of a warning or failed check. */
export function findings(report) {
  const out = [];
  for (const c of report?.checks ?? []) {
    if (SKIPPED_CHECKS.includes(c.key) || !["warning", "failed"].includes(c.status)) continue;
    // speed lists timings, not problems: the check itself is the one finding.
    if (c.key === "speed") out.push({ check: c, line: null });
    else if (!c.details.length) out.push({ check: c, line: c.summary });
    else for (const line of c.details) out.push({ check: c, line });
  }
  return out;
}

/** One page's report: which defects were found, which findings no defect explains. */
export function score(page, mode, report) {
  const mine = mode === "d" ? defects.filter((d) => d.page === page) : [];
  const fs = findings(report);
  const found = mine.filter((d) => fs.some((f) => d.rules.some((r) => ruleHits(r, f.check, f.line))));
  const unexplained = fs.filter((f) => !mine.some((d) => [...d.rules, ...(d.explains ?? [])].some((r) => ruleHits(r, f.check, f.line))));
  return {
    expected: mine.map((d) => d.id),
    found: found.map((d) => d.id),
    missed: mine.filter((d) => !found.includes(d)).map((d) => d.id),
    findings: fs.length,
    unexplained: unexplained.map((f) => `${f.check.key}: ${f.line ?? f.check.summary}`),
  };
}

const pct = (xs, p) => {
  const s = xs.filter((x) => x != null).sort((a, b) => a - b);
  return s.length ? s[Math.min(s.length - 1, Math.ceil((p / 100) * s.length) - 1)] : null;
};
const ratio = (a, b) => (b ? +(a / b).toFixed(3) : null);

/** results: [{mode, page, round, status, error, verdict, checks, score, wallMs, serverMs, checkerMs}] */
export function summarize(results) {
  const done = results.filter((r) => r.status === "done");
  const d = done.filter((r) => r.mode === "d");
  const c = done.filter((r) => r.mode === "c");
  const byKind = {};
  for (const def of defects) {
    const runs = d.filter((r) => r.page === def.page);
    const k = (byKind[def.kind] ??= { expected: 0, found: 0 });
    k.expected += runs.length;
    k.found += runs.filter((r) => r.score.found.includes(def.id)).length;
  }
  for (const k of Object.values(byKind)) k.recall = ratio(k.found, k.expected);
  const expected = d.reduce((n, r) => n + r.score.expected.length, 0);
  const found = d.reduce((n, r) => n + r.score.found.length, 0);
  const dFindings = d.reduce((n, r) => n + r.score.findings, 0);
  const dUnexplained = d.reduce((n, r) => n + r.score.unexplained.length, 0);
  // Flip rate: a page whose verdict, found defects or check statuses differ between rounds.
  const groups = new Map();
  for (const r of done) {
    const key = r.mode + r.page;
    groups.set(key, [...(groups.get(key) ?? []), `${r.verdict}|${r.score.found.join(",")}|${r.checks.map((k) => k.status).join(",")}`]);
  }
  const multi = [...groups.values()].filter((v) => v.length > 1);
  return {
    checks: results.length,
    errors: results.filter((r) => r.status !== "done").map((r) => `${r.mode}${r.page}: ${r.error}`),
    recall: ratio(found, expected),
    precision: ratio(dFindings - dUnexplained, dFindings),
    byKind,
    missed: [...new Set(d.flatMap((r) => r.score.missed))],
    unexplainedOnDefectPages: [...new Set(d.flatMap((r) => r.score.unexplained.map((u) => `${r.page}: ${u}`)))],
    falsePositivesOnClean: c.reduce((n, r) => n + r.score.unexplained.length, 0),
    falsePositiveLines: [...new Set(c.flatMap((r) => r.score.unexplained.map((u) => `${r.page}: ${u}`)))],
    flipRate: multi.length ? ratio(multi.filter((v) => new Set(v).size > 1).length, multi.length) : null,
    wallMs: { p50: pct(results.map((r) => r.wallMs), 50), p95: pct(results.map((r) => r.wallMs), 95) },
    serverMs: { p50: pct(done.map((r) => r.serverMs), 50), p95: pct(done.map((r) => r.serverMs), 95) },
    checkerMs: { p50: pct(done.map((r) => r.checkerMs), 50), p95: pct(done.map((r) => r.checkerMs), 95) },
  };
}

export function markdown(meta, s) {
  const rows = Object.entries(s.byKind)
    .map(([k, v]) => `| ${k} | ${v.found}/${v.expected} | ${v.recall ?? "—"} |`)
    .join("\n");
  const list = (xs) => (xs.length ? xs.map((x) => `- ${x}`).join("\n") : "- (none)");
  const ms = (o) => (o.p50 == null ? "—" : `${o.p50} / ${o.p95} ms`);
  return `# B01 — URL check on the bench site (${meta.via})

${meta.startedAt} · ATP \`${meta.commit}\` · ${meta.checks} checks (${meta.pages} pages × 2 modes × ${meta.repeat} rounds) · checks skipped: ${SKIPPED_CHECKS.join(", ")}

| Metric | Value |
|---|---|
| Recall | ${s.recall} |
| Precision (defect pages) | ${s.precision} |
| False positives on clean pages | ${s.falsePositivesOnClean} |
| Flip rate | ${s.flipRate ?? "— (needs BENCH_REPEAT ≥ 2)"} |
| Check errors | ${s.errors.length} |
| Wall time p50 / p95 | ${ms(s.wallMs)} |
| Queue + run (server) p50 / p95 | ${ms(s.serverMs)} |
| Checker only p50 / p95 | ${ms(s.checkerMs)} |

## Recall by kind

| Kind | Found | Recall |
|---|---|---|
${rows}

## Missed defects
${list(s.missed)}

## Findings no defect explains (defect pages)
${list(s.unexplainedOnDefectPages)}

## False positives (clean pages)
${list(s.falsePositiveLines)}

## Errors
${list(s.errors)}
`;
}

/** Writes bench/results/B01-<time>.json and .md (or into BENCH_OUT), prints the headline. */
export function writeResults(meta, results) {
  try {
    meta.commit ??= execSync("git rev-parse --short HEAD", { cwd: new URL("..", import.meta.url), stdio: ["ignore", "pipe", "ignore"] }).toString().trim();
  } catch {
    meta.commit = process.env.BENCH_COMMIT || "unknown";
  }
  const summary = summarize(results);
  const out = process.env.BENCH_OUT ? new URL(`file://${process.env.BENCH_OUT.replace(/\/?$/, "/")}`) : new URL("./results/", import.meta.url);
  mkdirSync(out, { recursive: true });
  const stamp = meta.startedAt.replace(/[-:]/g, "").replace(/\.\d+Z$/, "Z");
  const name = `B01-${meta.via}-${stamp}`;
  writeFileSync(new URL(`${name}.json`, out), JSON.stringify({ meta, summary, results }, null, 2));
  writeFileSync(new URL(`${name}.md`, out), markdown(meta, summary));
  console.log(`\nrecall ${summary.recall} · precision ${summary.precision} · clean FP ${summary.falsePositivesOnClean} · flip ${summary.flipRate ?? "—"} · errors ${summary.errors.length}`);
  console.log(`${name}.md`);
  return summary;
}

export const log = (r) =>
  process.stdout.write(
    `${r.mode}${r.page} #${r.round}: ${r.status} ${r.verdict ?? ""} ${r.score ? `found ${r.score.found.length}/${r.score.expected.length}, unexplained ${r.score.unexplained.length}` : r.error}\n`,
  );
