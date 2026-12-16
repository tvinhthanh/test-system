// The bench site (docs/test-benchmark-plan.md §2): a few pages with defects
// whose answers are known. Every page exists twice:
//   /d/<page>  with the defects listed in defects.jsonl turned on
//   /c/<page>  the same page with every defect off: a check that reports
//              anything here reports a false positive
// Each defect sits between <!--defect:ID--> markers so a test can prove it
// is present in /d/ and absent in /c/. No dependencies: `node server.mjs`.
import http from "node:http";
import { pathToFileURL } from "node:url";

const PAGES = ["", "shop", "about", "app", "slow", "wide", "form"];
const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

/** The defect's HTML in defect mode, the clean HTML otherwise. */
const defect = (on, id, bad, good = "") => (on ? `<!--defect:${id}-->${bad}<!--/defect-->` : good);

function layout(on, m, { title = "", lang = true, description = true, h1 = "", viewport = true, body }) {
  const nav = PAGES.map((p) => `<li><a href="/${m}/${p}">${p || "home"}</a></li>`).join("");
  return `<!doctype html>
<html${lang ? ' lang="en"' : ""}>
<head>
<meta charset="utf-8">
${viewport ? '<meta name="viewport" content="width=device-width, initial-scale=1">' : ""}
${title ? `<title>${esc(title)}</title>` : ""}
${description ? `<meta name="description" content="ATP bench site: ${esc(title || "page")}">` : ""}
<style>body{font:16px/1.5 system-ui,sans-serif;margin:0 auto;max-width:720px;padding:16px;color:#111;background:#fff}</style>
</head>
<body>
<header><nav aria-label="Pages"><ul>${nav}</ul></nav></header>
<main>
${h1 ? `<h1>${esc(h1)}</h1>` : ""}
${body}
</main>
</body>
</html>`;
}

const pages = {
  "": (on, m) =>
    layout(on, m, {
      title: "Bench home",
      h1: "Bench home",
      body: `<p>Links to every page, and two that no longer exist.</p>
<ul>
<li><a href="/${m}/shop">Shop</a></li>
${defect(on, "home-broken-link", `<li><a href="/${m}/gone">Gone</a></li>`)}
${defect(on, "home-broken-link-2", `<li><a href="/${m}/old-pricing">Old pricing</a></li>`)}
</ul>`,
    }),
  shop: (on, m) =>
    layout(on, m, {
      title: "Shop",
      h1: "Shop",
      body: `${defect(on, "shop-img-alt", `<img src="/static/product.svg" width="160" height="120">`, `<img src="/static/product.svg" width="160" height="120" alt="A blue mug">`)}
<form>
${defect(on, "shop-input-label", `<input name="q">`, `<label>Search <input name="q"></label>`)}
${defect(on, "shop-button-name", `<button type="submit"><svg width="16" height="16" aria-hidden="true"><circle cx="8" cy="8" r="6"/></svg></button>`, `<button type="submit">Search</button>`)}
</form>
${defect(on, "shop-contrast", `<p style="color:#c8c8c8">Free shipping over 50 €</p>`, `<p>Free shipping over 50 €</p>`)}`,
    }),
  about: (on, m) =>
    layout(on, m, {
      title: on ? "" : "About",
      lang: !on,
      description: !on,
      h1: on ? "" : "About",
      viewport: !on,
      body: `${on ? "<!--defect:about-no-title--><!--/defect--><!--defect:about-no-lang--><!--/defect--><!--defect:about-no-description--><!--/defect--><!--defect:about-no-h1--><!--/defect--><!--defect:about-no-viewport--><!--/defect-->" : ""}
<p>Who runs this bench site.</p>
${defect(on, "about-link-name", `<a href="/${m}/"><svg width="16" height="16" aria-hidden="true"><rect width="16" height="16"/></svg></a>`, `<a href="/${m}/">Back home</a>`)}`,
    }),
  app: (on, m) =>
    layout(on, m, {
      title: "App",
      h1: "App",
      body: `<p id="out">Ready.</p>
${defect(on, "app-error-on-load", `<script>throw new Error("bench-boom-on-load");</script>`)}
${defect(on, "app-unhandled-rejection", `<script>Promise.reject(new Error("bench-unhandled-rejection"));</script>`)}
${defect(on, "app-console-error", `<script>console.error("bench-console-error");</script>`)}
${defect(on, "app-missing-script", `<script src="/static/missing.js"></script>`)}
${defect(on, "app-missing-image", `<img src="/static/missing.png" alt="Logo" width="80" height="40">`, `<img src="/static/product.svg" alt="Logo" width="80" height="40">`)}`,
    }),
  slow: (on, m) =>
    layout(on, m, {
      title: "Slow",
      h1: "Slow",
      body: `${defect(on, "slow-lcp", `<link rel="stylesheet" href="/static/late.css?delay=3200">`, `<link rel="stylesheet" href="/static/late.css">`)}
<p>Nothing on this page paints before its stylesheet arrives.</p>`,
    }),
  wide: (on, m) =>
    layout(on, m, {
      title: "Wide",
      h1: "Wide",
      body: `${defect(on, "wide-overflow", `<div style="width:1200px">A table laid out for desktop only.</div>`, `<div style="max-width:100%">A table that fits.</div>`)}`,
    }),
  form: (on, m) =>
    layout(on, m, {
      title: "Form",
      h1: "Form",
      body: `<form>
${defect(on, "form-select-name", `<select name="country"><option>VN</option><option>SG</option></select>`, `<label>Country <select name="country"><option>VN</option><option>SG</option></select></label>`)}
${defect(on, "form-aria-invalid-value", `<div role="checkbox" aria-checked="perhaps" tabindex="0">Send me news</div>`, `<div role="checkbox" aria-checked="false" tabindex="0">Send me news</div>`)}
</form>
${defect(on, "form-frame-title", `<iframe src="/static/frame.html" width="300" height="80"></iframe>`, `<iframe src="/static/frame.html" width="300" height="80" title="Opening hours"></iframe>`)}`,
    }),
};

const PRODUCT = `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="120"><rect width="160" height="120" fill="#2b6cb0"/></svg>`;
const FRAME = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Opening hours</title></head><body><p>Mon–Fri 9–17</p></body></html>`;

export function handler(req, res) {
  const url = new URL(req.url, "http://bench");
  const send = (code, type, body) => res.writeHead(code, { "Content-Type": type, "Cache-Control": "no-store" }).end(req.method === "HEAD" ? undefined : body);
  if (url.pathname === "/healthz") return send(200, "text/plain", "ok");
  if (url.pathname === "/static/product.svg") return send(200, "image/svg+xml", PRODUCT);
  if (url.pathname === "/static/frame.html") return send(200, "text/html; charset=utf-8", FRAME);
  if (url.pathname === "/static/late.css") {
    const delay = Math.min(Number(url.searchParams.get("delay")) || 0, 10_000);
    return void setTimeout(() => send(200, "text/css", "main{border-top:4px solid #2f855a}"), delay);
  }
  const m = /^\/([dc])\/([a-z]*)$/.exec(url.pathname);
  if (m && Object.hasOwn(pages, m[2])) return send(200, "text/html; charset=utf-8", pages[m[2]](m[1] === "d", m[1]));
  if (url.pathname === "/") return send(200, "text/html; charset=utf-8", `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Bench</title></head><body><main><h1>Bench</h1><a href="/d/">with defects</a> · <a href="/c/">clean</a></main></body></html>`);
  send(404, "text/plain", "not here");
}

export const PAGE_PATHS = PAGES.map((p) => `/${p}`);

export function startSite(port = 0, host = "127.0.0.1") {
  const server = http.createServer(handler);
  return new Promise((resolve) => server.listen(port, host, () => resolve(server)));
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const port = Number(process.env.PORT) || 8080;
  const server = await startSite(port, process.env.HOST || "0.0.0.0");
  console.log(`bench site on :${server.address().port} — /d/ with defects, /c/ clean`);
}
