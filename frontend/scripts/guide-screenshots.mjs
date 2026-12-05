// Screenshots for the user guide (HDSD): the real Vue app against the real
// api, one full-page picture per screen, named in reading order. Detail
// screens are reached the way a person reaches them — the first link of the
// list page — so the pictures show real data, not fixtures.
//
//   ATP_UI=https://localhost:8443 \
//   ATP_EMAIL=maintainer@… ATP_PASSWORD=… \            project screens
//   ATP_TEAM_EMAIL=wsadmin@… ATP_TEAM_PASSWORD=… \     team / workspace screens (optional)
//   ATP_OWNER_EMAIL=… ATP_OWNER_PASSWORD=… ATP_OWNER_TOTP=<base32> \  organization screens (optional)
//   ATP_GUIDE_OUT=../docs/hdsd/images \
//     node scripts/guide-screenshots.mjs
//
// Writes <out>/NN-name.png and <out>/index.json (file, screen, role, path),
// and exits 1 if a screen shows an error, a console error or a non-2xx /v1
// call other than the ones a screen expects. Passwords and codes are read
// from the environment only and never written anywhere.
import { createHmac } from "node:crypto";
import { mkdirSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { chromium } from "playwright-core";

const base = (process.env.ATP_UI || "https://localhost:8443").replace(
  /\/$/,
  "",
);
const out = resolve(process.env.ATP_GUIDE_OUT || "../docs/hdsd/images");
const channel = process.env.ATP_BROWSER_CHANNEL || "chrome";
if (!process.env.ATP_EMAIL || !process.env.ATP_PASSWORD) {
  console.error(
    "ATP_EMAIL and ATP_PASSWORD are required (a maintainer of a project with data)",
  );
  process.exit(2);
}
mkdirSync(out, { recursive: true });

const browser = await chromium.launch({
  ...(channel === "bundled" ? {} : { channel }),
  headless: true,
});
const shots = [];
const problems = [];
let n = 0;

// RFC 6238 TOTP (SHA-1, 30 s, 6 digits) from a base32 secret.
function totp(secret) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret.replace(/=+$/, "").toUpperCase())
    bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const h = createHmac("sha1", key).update(counter).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1e6).padStart(6, "0");
}

async function session(role, { width = 1440, height = 900 } = {}) {
  const ctx = await browser.newContext({
    viewport: { width, height },
    ignoreHTTPSErrors: true,
    locale: "en-US",
  });
  const page = await ctx.newPage();
  page.on("pageerror", (e) =>
    problems.push(`[${role}] pageerror on ${page.url()}: ${e.message}`),
  );
  page.on("console", (m) => {
    // Chrome logs every non-2xx resource; those are judged from the responses.
    if (m.type() === "error" && !/Failed to load resource/.test(m.text()))
      problems.push(
        `[${role}] console on ${page.url()}: ${m.text().slice(0, 200)}`,
      );
  });
  page.on("response", (r) => {
    const u = new URL(r.url());
    if (!u.pathname.startsWith("/v1/") || r.status() < 400) return;
    // An anonymous bootstrap and a role's own "not for you" answers are expected.
    if (r.status() === 401 && u.pathname === "/v1/session") return;
    if (r.status() === 403 || r.status() === 404) return;
    problems.push(
      `[${role}] ${r.request().method()} ${u.pathname} → ${r.status()} on ${page.url()}`,
    );
  });
  return { ctx, page };
}

async function settle(page) {
  await page
    .waitForLoadState("networkidle", { timeout: 15_000 })
    .catch(() => {});
  // Skeletons and spinners go away when the data is in.
  await page
    .waitForFunction(
      () =>
        !document.querySelector(
          '[aria-busy="true"], .animate-pulse, .animate-spin',
        ),
      null,
      { timeout: 10_000 },
    )
    .catch(() => {});
  await page.waitForTimeout(400);
}

async function shot(page, role, name, screen) {
  await settle(page);
  const file = `${String(++n).padStart(2, "0")}-${name}.png`;
  // A full-page capture cuts the fixed sidebar at the first screen; a window
  // as tall as the page draws the whole layout as a person would see it.
  const size = page.viewportSize();
  const tall = await page.evaluate(() =>
    Math.max(
      document.documentElement.scrollHeight,
      ...[
        ...document.querySelectorAll(
          "main, [data-scroll], .overflow-y-auto, .overflow-auto",
        ),
      ].map((e) => e.scrollHeight + e.getBoundingClientRect().top),
    ),
  );
  const height = Math.min(Math.max(size.height, Math.ceil(tall)), 6000);
  if (height > size.height) {
    await page.setViewportSize({ width: size.width, height });
    await page.waitForTimeout(300);
  }
  await page.screenshot({ path: `${out}/${file}` });
  if (height > size.height) await page.setViewportSize(size);
  const path = new URL(page.url()).pathname;
  const alert = await page
    .locator('[role="alert"]')
    .first()
    .innerText({ timeout: 300 })
    .catch(() => "");
  if (/went wrong|could not load|failed to load/i.test(alert))
    problems.push(
      `[${role}] ${file}: the screen says “${alert.trim().slice(0, 150)}”`,
    );
  shots.push({ file, screen, role, path });
  console.log(`${file}  ${role.padEnd(10)} ${path}`);
}

async function open(page, role, name, screen, path) {
  await page.goto(base + path, { waitUntil: "domcontentloaded" });
  await shot(page, role, name, screen);
}

// Follows the first link on the current page whose path matches, then shoots.
async function follow(page, role, name, screen, pattern) {
  const href = await page.evaluate((src) => {
    const re = new RegExp(src);
    const a = [...document.querySelectorAll("a[href]")].find((x) =>
      re.test(new URL(x.href).pathname),
    );
    return a ? new URL(a.href).pathname + new URL(a.href).search : "";
  }, pattern.source);
  if (!href) {
    console.log(
      `--  ${role.padEnd(10)} ${screen}: no link on ${new URL(page.url()).pathname} (no data yet) — skipped`,
    );
    return false;
  }
  await open(page, role, name, screen, href);
  return true;
}

async function signIn(
  page,
  role,
  email,
  password,
  secret,
  { shoot = false } = {},
) {
  await page.goto(base + "/sign-in", { waitUntil: "domcontentloaded" });
  await page.locator('input[autocomplete="username"]').waitFor();
  if (shoot === true) await shot(page, "anonymous", "sign-in", "Sign in");
  await page.locator('input[autocomplete="username"]').fill(email);
  await page.locator('input[autocomplete="current-password"]').fill(password);
  await page.locator('button[type="submit"]').first().click();
  const code = page.locator("#mfa-code");
  const which = await Promise.race([
    code.waitFor({ timeout: 15_000 }).then(() => "mfa"),
    page
      .waitForURL((u) => !u.pathname.startsWith("/sign-in"), {
        timeout: 15_000,
      })
      .then(() => "in"),
  ]).catch(() => "stuck");
  if (which === "mfa") {
    if (!secret)
      throw new Error(
        `${role}: this account asks for a code; set its TOTP secret`,
      );
    if (shoot) await shot(page, role, "sign-in-code", "Sign-in code (MFA)");
    await code.fill(totp(secret));
    await page.locator('button[type="submit"]').first().click();
    await page.waitForURL((u) => !u.pathname.startsWith("/sign-in"), {
      timeout: 15_000,
    });
  } else if (which === "stuck") {
    throw new Error(`${role}: still on the sign-in page`);
  }
  await settle(page);
}

// ATP_MAILPIT (e.g. http://127.0.0.1:8025): the screens a mailed link opens.
// Nothing is completed — no password is changed, an invitation is revoked.
const mailpit = (process.env.ATP_MAILPIT || "").replace(/\/$/, "");
async function mailedLink(to, path) {
  const t0 = Date.now();
  while (Date.now() - t0 < 30_000) {
    const found = await fetch(
      `${mailpit}/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`,
    ).then((r) => r.json());
    for (const m of found.messages || []) {
      const msg = await fetch(`${mailpit}/api/v1/message/${m.ID}`).then((r) =>
        r.json(),
      );
      const link = (msg.Text || "").match(
        new RegExp(`https?://\\S+(${path}#\\S+)`),
      );
      if (link) return link[1];
    }
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw new Error(`no ${path} mail for ${to} in Mailpit`);
}
// A /v1 call from the signed-in page, with its CSRF cookie as the app sends it.
const api = (page, method, path, body) =>
  page.evaluate(
    async ({ method, path, body }) => {
      const csrf = (document.cookie.match(/(?:^|; )atp_csrf=([^;]+)/) || [])[1];
      const r = await fetch(path, {
        method,
        headers: {
          "content-type": "application/json",
          ...(csrf ? { "x-csrf-token": decodeURIComponent(csrf) } : {}),
        },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status: r.status, json: await r.json().catch(() => null) };
    },
    { method, path, body },
  );
let project = process.env.ATP_PROJECT || "";

// ---- anonymous screens --------------------------------------------------
{
  const { ctx, page } = await session("anonymous");
  await open(
    page,
    "anonymous",
    "forgot-password",
    "Forgot password",
    "/forgot",
  );
  if (mailpit) {
    // Ask for a reset link for the maintainer, then open (not submit) it.
    const email = page
      .locator('input[type="email"], input[autocomplete="username"]')
      .first();
    await email.fill(process.env.ATP_EMAIL);
    await page.locator('button[type="submit"]').first().click();
    await shot(
      page,
      "anonymous",
      "forgot-password-sent",
      "Forgot password: link sent",
    );
    const link = await mailedLink(process.env.ATP_EMAIL, "/reset");
    await open(
      page,
      "anonymous",
      "reset-password",
      "Set a new password (mailed link)",
      link,
    );
  }
  await open(page, "anonymous", "sign-up", "Sign up", "/signup");
  await ctx.close();
}

// ---- project screens (maintainer) ---------------------------------------
{
  const role = "maintainer";
  const { ctx, page } = await session(role);
  await signIn(
    page,
    role,
    process.env.ATP_EMAIL,
    process.env.ATP_PASSWORD,
    process.env.ATP_TOTP,
    { shoot: true },
  );
  const fromLinks = await page.evaluate(() => {
    const a = [...document.querySelectorAll("a[href]")]
      .map((x) => new URL(x.href).pathname.match(/^\/p\/([^/]+)\//))
      .find(Boolean);
    return a ? a[1] : "";
  });
  project =
    project ||
    (new URL(page.url()).pathname.match(/\/p\/([^/]+)/) || [])[1] ||
    fromLinks;
  if (!project)
    throw new Error(
      `no project after sign-in (at ${page.url()}); set ATP_PROJECT`,
    );
  const p = `/p/${project}`;
  await shot(page, role, "home", "Home after sign-in");
  await open(page, role, "overview", "Project overview", `${p}/overview`);
  await open(page, role, "guide", "Getting started guide", `${p}/guide`);

  // Automated results
  await open(page, role, "runs", "Test runs", `${p}/runs`);
  if (
    await follow(
      page,
      role,
      "run-detail",
      "One run",
      new RegExp(`^${p}/runs/[^/]+$`),
    )
  )
    (await follow(
      page,
      role,
      "result-detail",
      "One result: attempts, error, artifacts, investigation, triage",
      /\/results\/[^/]+$/,
    )) ||
      (await follow(page, role, "result-detail", "One result", /\/results\//));
  await open(page, role, "tests", "Tests", `${p}/tests`);
  await follow(
    page,
    role,
    "test-history",
    "A test's history",
    /\/tests\/[^/]+\/history$/,
  );
  await open(page, role, "flaky", "Flaky tests", `${p}/flaky`);
  await open(page, role, "review", "Review queue", `${p}/review`);

  // Test management
  await open(page, role, "requirements", "Requirements", `${p}/requirements`);
  await open(page, role, "cases", "Test cases", `${p}/cases`);
  await follow(
    page,
    role,
    "case-detail",
    "One test case",
    new RegExp(`^${p}/cases/[^/]+$`),
  );
  await open(page, role, "plans", "Test plans", `${p}/plans`);
  if (
    await follow(
      page,
      role,
      "plan-detail",
      "One test plan",
      new RegExp(`^${p}/plans/[^/]+$`),
    )
  )
    await follow(
      page,
      role,
      "plan-run",
      "Running a plan (executions)",
      new RegExp(`^${p}/plans/[^/]+/run$`),
    );
  await open(page, role, "start", "Start testing", `${p}/start`);
  await open(
    page,
    role,
    "specialized-results",
    "Specialized results",
    `${p}/specialized-results`,
  );
  await open(page, role, "releases", "Releases", `${p}/releases`);
  await follow(
    page,
    role,
    "release-detail",
    "One release and its gate",
    new RegExp(`^${p}/releases/[^/]+$`),
  );

  // Automated checks
  await open(page, role, "url-checks", "URL checks", `${p}/url-checks`);
  await follow(
    page,
    role,
    "url-check-detail",
    "One URL check",
    new RegExp(`^${p}/url-checks/[^/]+$`),
  );
  // Auto test has three tabs; each is a screen of its own in the guide.
  const autoTab = async (label, name, screen) => {
    await page.goto(base + `${p}/auto`, { waitUntil: "domcontentloaded" });
    await settle(page);
    if (label)
      await page.getByRole("tab", { name: label, exact: true }).click();
    await shot(page, role, name, screen);
  };
  await autoTab("", "auto-test", "Auto test: cases");
  await autoTab("Runs", "auto-test-runs", "Auto test: runs");
  await follow(
    page,
    role,
    "auto-run-detail",
    "One auto-test run",
    /\/auto\/runs\/[^/]+$/,
  );
  await autoTab("Site scan", "auto-test-scan", "Auto test: site scan");
  await follow(
    page,
    role,
    "auto-scan-detail",
    "One site scan",
    /\/auto\/scans\/[^/]+$/,
  );
  await open(page, role, "load-runs", "Load tests", `${p}/load-runs`);
  await follow(
    page,
    role,
    "load-run-detail",
    "One load test",
    new RegExp(`^${p}/load-runs/[^/]+$`),
  );
  await open(page, role, "script-runs", "Script runs", `${p}/script-runs`);
  await follow(
    page,
    role,
    "script-run-detail",
    "One script run",
    new RegExp(`^${p}/script-runs/[^/]+$`),
  );

  // Project settings
  await open(page, role, "roi", "ROI", `${p}/roi`);
  await open(page, role, "tokens", "CI tokens", `${p}/tokens`);
  await open(page, role, "members", "Project members", `${p}/members`);
  await open(
    page,
    role,
    "account-security",
    "Account security (password, MFA)",
    "/account/security",
  );

  // The same screens on a phone.
  const phone = await session(role, { width: 390, height: 844 });
  await phone.ctx.addCookies(await ctx.cookies());
  await open(
    phone.page,
    role,
    "phone-overview",
    "Project overview on a phone",
    `${p}/overview`,
  );
  await open(
    phone.page,
    role,
    "phone-runs",
    "Test runs on a phone",
    `${p}/runs`,
  );
  await phone.ctx.close();
  await ctx.close();
}

// ---- team / workspace screens -------------------------------------------
if (process.env.ATP_TEAM_EMAIL && process.env.ATP_TEAM_PASSWORD) {
  const role = "ws-admin";
  const { ctx, page } = await session(role);
  await signIn(
    page,
    role,
    process.env.ATP_TEAM_EMAIL,
    process.env.ATP_TEAM_PASSWORD,
    process.env.ATP_TEAM_TOTP,
  );
  await open(page, role, "team", "Team: organizations and workspaces", "/team");
  await follow(
    page,
    role,
    "workspace",
    "One workspace: projects and members",
    /^\/team\/workspaces\/[^/]+$/,
  );
  if (mailpit && project) {
    // Invite an address nobody uses, open the mailed link, then revoke it.
    const invitee = `guide-invitee-${Date.now()}@example.com`;
    const inv = await api(page, "POST", `/v1/projects/${project}/members`, {
      email: invitee,
      role: "member",
    });
    if (inv.status !== 202 && inv.status !== 201)
      problems.push(`[${role}] invite ${invitee}: HTTP ${inv.status}`);
    else {
      await open(
        page,
        role,
        "members-invited",
        "Project members with an open invitation",
        `/p/${project}/members`,
      );
      const link = await mailedLink(invitee, "/invite");
      const anon = await session("anonymous");
      await open(
        anon.page,
        "anonymous",
        "accept-invitation",
        "Accept an invitation (mailed link)",
        link,
      );
      await anon.ctx.close();
      const open_ = await api(
        page,
        "GET",
        `/v1/projects/${project}/invitations`,
      );
      const mine = (open_.json?.items || []).find((x) => x.email === invitee);
      if (mine)
        await api(
          page,
          "DELETE",
          `/v1/projects/${project}/invitations/${mine.id}`,
        );
    }
  }
  await ctx.close();
}

// ---- organization screens (owner, with MFA) -----------------------------
if (process.env.ATP_OWNER_EMAIL && process.env.ATP_OWNER_PASSWORD) {
  const role = "org-owner";
  const { ctx, page } = await session(role);
  await signIn(
    page,
    role,
    process.env.ATP_OWNER_EMAIL,
    process.env.ATP_OWNER_PASSWORD,
    process.env.ATP_OWNER_TOTP,
    { shoot: "code" },
  );
  await open(page, role, "owner-team", "Team (organization owner)", "/team");
  if (
    await follow(
      page,
      role,
      "organization",
      "One organization: members, access requests",
      /^\/team\/organizations\/[^/]+$/,
    )
  ) {
    const org = new URL(page.url()).pathname;
    await open(
      page,
      role,
      "organization-ai",
      "Organization AI settings",
      `${org}/ai`,
    );
    await open(
      page,
      role,
      "organization-usage",
      "Organization usage",
      `${org}/usage`,
    );
  }
  await ctx.close();
}

await browser.close();
writeFileSync(`${out}/index.json`, JSON.stringify(shots, null, 2) + "\n");
console.log(`\n${shots.length} screenshots in ${out}`);
if (problems.length) {
  console.log(`\n${problems.length} problem(s):`);
  for (const x of problems) console.log("  " + x);
  process.exit(1);
}
