// Every defect in defects.jsonl is on in /d/ and off in /c/, the clean pages
// link only to pages that answer, and the defect pages' broken links do 404.
import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { PAGE_PATHS, startSite } from "./server.mjs";

const defects = readFileSync(new URL("./defects.jsonl", import.meta.url), "utf8").trim().split("\n").map((l) => JSON.parse(l));
let server, base;
const get = async (path) => {
  const r = await fetch(base + path);
  return { status: r.status, text: await r.text() };
};
const marked = (html) => [...html.matchAll(/<!--defect:([a-z0-9-]+)-->/g)].map((m) => m[1]);

before(async () => {
  server = await startSite();
  base = `http://127.0.0.1:${server.address().port}`;
});
after(() => server.close());

test("defects.jsonl is well formed and names pages that exist", () => {
  const ids = new Set();
  for (const d of defects) {
    assert.ok(/^[a-z0-9-]+$/.test(d.id), d.id);
    assert.ok(!ids.has(d.id), `duplicate ${d.id}`);
    ids.add(d.id);
    assert.ok(PAGE_PATHS.includes(d.page), `${d.id}: no page ${d.page}`);
    assert.ok(d.rules?.length, `${d.id}: no rules`);
    for (const r of [...d.rules, ...(d.explains ?? [])]) {
      assert.ok(r.check, `${d.id}: rule without check`);
      if (r.re) new RegExp(r.re);
    }
  }
});

test("each defect is on in /d/ and off in /c/, and every marker is listed", async () => {
  const listed = new Set(defects.map((d) => d.id));
  for (const page of PAGE_PATHS) {
    const bad = await get(`/d${page}`);
    const good = await get(`/c${page}`);
    assert.equal(bad.status, 200);
    assert.equal(good.status, 200);
    const on = marked(bad.text);
    assert.deepEqual(marked(good.text), [], `/c${page} has a defect marker`);
    for (const id of on) assert.ok(listed.has(id), `/d${page} marks ${id}, which defects.jsonl does not list`);
    for (const d of defects.filter((d) => d.page === page)) assert.ok(on.includes(d.id), `${d.id} not on in /d${page}`);
  }
});

test("clean pages link only to pages that answer; the broken links 404", async () => {
  for (const page of PAGE_PATHS) {
    const { text } = await get(`/c${page}`);
    for (const [, href] of text.matchAll(/href="([^"]+)"/g)) assert.equal((await get(href)).status, 200, `/c${page} → ${href}`);
  }
  assert.equal((await get("/d/gone")).status, 404);
  assert.equal((await get("/d/old-pricing")).status, 404);
  assert.equal((await get("/static/missing.js")).status, 404);
});

test("the late stylesheet really is late, and only in defect mode", async () => {
  const t0 = Date.now();
  await get("/static/late.css");
  assert.ok(Date.now() - t0 < 1000);
  assert.match((await get("/d/slow")).text, /late\.css\?delay=\d+/);
  assert.doesNotMatch((await get("/c/slow")).text, /delay=/);
});
