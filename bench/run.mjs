// B01 through ATP (docs/test-benchmark-plan.md §4): URL checks against the
// bench site via the public API only — the same calls the dashboard makes —
// so queue time and the worker count too. See direct.mjs for the checker
// alone, without ATP.
//
//   ATP_UI=https://localhost:8443 ATP_EMAIL=… ATP_PASSWORD=… ATP_PROJECT=<uuid> \
//   BENCH_SITE=http://atp-bench-site:8080 node bench/run.mjs
//
// BENCH_SITE is the site's address as the checker sees it; a site on a Docker
// network needs URLCHECK_ALLOW_PRIVATE=on, so run this on a bench server, not
// a server people use. BENCH_REPEAT runs every page that many times (flip
// rate needs ≥ 2). Passwords come from the environment only.
import { PAGE_PATHS } from "./site/server.mjs";
import { log, score, writeResults } from "./score.mjs";

const env = (k, d) => process.env[k] ?? d ?? (console.error(`missing ${k}`), process.exit(2));
const UI = env("ATP_UI", "https://localhost:8443").replace(/\/$/, "");
const EMAIL = env("ATP_EMAIL");
const PASSWORD = env("ATP_PASSWORD");
const PROJECT = env("ATP_PROJECT");
const SITE = env("BENCH_SITE").replace(/\/$/, "");
const REPEAT = Math.max(1, Number(env("BENCH_REPEAT", "1")));
const WAITING = 4; // the API lets 5 checks wait per project

let cookie = "";
let csrf = "";
async function api(method, path, body) {
  const headers = { cookie, origin: UI, "x-csrf-token": csrf };
  if (body) headers["content-type"] = "application/json";
  const r = await fetch(UI + path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  for (const c of r.headers.getSetCookie()) {
    const [kv] = c.split(";");
    const name = kv.slice(0, kv.indexOf("="));
    cookie = [...cookie.split("; ").filter((x) => x && !x.startsWith(name + "=")), kv].join("; ");
    if (name === "atp_csrf") csrf = kv.slice(name.length + 1);
  }
  return { status: r.status, json: r.status === 204 ? null : await r.json().catch(() => null) };
}
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

async function runOne(job) {
  const t0 = Date.now();
  let r;
  for (;;) {
    r = await api("POST", `/v1/projects/${PROJECT}/url-checks`, { url: `${SITE}/${job.mode}${job.page}` });
    if (r.status !== 429) break;
    await wait(2000);
  }
  if (r.status !== 202) return { ...job, status: "error", error: `create: ${r.status} ${JSON.stringify(r.json)}`, wallMs: Date.now() - t0, checks: [] };
  for (;;) {
    await wait(1500);
    const c = (await api("GET", `/v1/projects/${PROJECT}/url-checks/${r.json.id}`)).json;
    if (c?.status !== "done" && c?.status !== "error") continue;
    return {
      ...job,
      id: c.id,
      status: c.status,
      error: c.error,
      verdict: c.verdict,
      wallMs: Date.now() - t0,
      serverMs: c.finishedAt ? Date.parse(c.finishedAt) - Date.parse(c.createdAt) : null,
      checkerMs: c.report?.durationMs ?? null,
      checks: (c.report?.checks ?? []).map((k) => ({ key: k.key, status: k.status })),
      score: c.status === "done" ? score(job.page, job.mode, c.report) : null,
    };
  }
}

const startedAt = new Date().toISOString();
await api("GET", "/v1/session");
const login = await api("POST", "/v1/session", { email: EMAIL, password: PASSWORD });
if (login.status >= 300) throw new Error(`sign-in: ${login.status} ${JSON.stringify(login.json)}`);
const jobs = [];
for (let round = 1; round <= REPEAT; round++) for (const mode of ["d", "c"]) for (const page of PAGE_PATHS) jobs.push({ mode, page, round });
const results = [];
let next = 0;
await Promise.all(
  Array.from({ length: WAITING }, async () => {
    while (next < jobs.length) {
      const res = await runOne(jobs[next++]);
      results.push(res);
      log(res);
    }
  }),
);
writeResults({ via: "api", startedAt, ui: UI, site: SITE, repeat: REPEAT, pages: PAGE_PATHS.length, checks: jobs.length, node: process.version }, results);
