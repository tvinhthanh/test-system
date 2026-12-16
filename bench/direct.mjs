// B01 on the checker alone (docs/test-benchmark-plan.md §4): the bench site on
// 127.0.0.1 and the checker's own runCheck, with the same policy its tests use
// (allow 127.0.0.1 only). No ATP, no queue, no server setting touched — for
// CI and for checking the scoring. Needs checker/node_modules (npm ci there)
// and its browsers, e.g. inside atp/sandbox-playwright:
//
//   node bench/direct.mjs            BENCH_REPEAT=3 for a flip rate
import { chromium } from "../checker/node_modules/playwright/index.mjs";
import { runCheck } from "../checker/src/check.mjs";
import { PAGE_PATHS, startSite } from "./site/server.mjs";
import { log, score, writeResults } from "./score.mjs";

const REPEAT = Math.max(1, Number(process.env.BENCH_REPEAT || "1"));
const startedAt = new Date().toISOString();
const site = await startSite();
const base = `http://127.0.0.1:${site.address().port}`;
const browser = await chromium.launch();
const policy = { allow: ["127.0.0.1"] };
const results = [];
try {
  for (let round = 1; round <= REPEAT; round++)
    for (const mode of ["d", "c"])
      for (const page of PAGE_PATHS) {
        const t0 = Date.now();
        let res;
        try {
          const { report } = await runCheck(browser, `${base}/${mode}${page}`, policy);
          res = {
            mode, page, round, status: "done", verdict: report.verdict, wallMs: Date.now() - t0, serverMs: null, checkerMs: report.durationMs ?? null,
            checks: report.checks.map((k) => ({ key: k.key, status: k.status })),
            score: score(page, mode, report),
            report: process.env.BENCH_KEEP_REPORTS ? report : undefined,
          };
        } catch (err) {
          res = { mode, page, round, status: "error", error: String(err?.message ?? err).split("\n")[0], wallMs: Date.now() - t0, checks: [] };
        }
        results.push(res);
        log(res);
      }
} finally {
  await browser.close();
  site.close();
}
writeResults({ via: "direct", startedAt, site: "127.0.0.1 (in process)", repeat: REPEAT, pages: PAGE_PATHS.length, checks: results.length, node: process.version }, results);
