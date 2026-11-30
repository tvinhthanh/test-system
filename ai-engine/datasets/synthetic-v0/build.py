"""Builds failures.jsonl: 32 hand-written failures (the 8 smoke cases + 24),
4–5 per category, in the shape query.InvestigationEvidence gives the agent
and the rules.

SYNTHETIC, written by the same people who wrote the rules — a known bias:
messages were taken from real Playwright/Node wording, and on purpose many
do NOT give the category away (an assertion that is really missing data, a
timeout that is really a third party). The labels are judgements recorded
in each case's "note". Scores on this set are labelled synthetic and never
reported as quality (ADR-002 §3.1); it exists so E01–E05 can be compared
on equal input before real confirmed failures exist.

Rebuild with: python datasets/synthetic-v0/build.py
"""

from __future__ import annotations

import importlib.util
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from atp_ai.casegen import case, history, write  # noqa: E402

_spec = importlib.util.spec_from_file_location("smoke_build", ROOT / "datasets" / "smoke" / "build.py")
_smoke = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(_smoke)

APP = "https://staging.shop.test"

NEW = [
    # ---- test_bug: the test is wrong or out of date; the app is fine.
    case("save-button-ambiguous", "test_bug", "settings › saves profile", "tests/settings.spec.ts",
         "Error: locator.click: Error: strict mode violation: getByRole('button', { name: 'Save' }) resolved to 2 elements:\n    1) <button>Save</button> aka getByRole('button', { name: 'Save', exact: true })\n    2) <button>Save draft</button> aka getByRole('button', { name: 'Save draft' })",
         "    at /repo/tests/settings.spec.ts:22:58",
         history("ffpppppppppppppppppp", commit_split=2),
         note="A second button matching the name appeared; the locator needs exact: true."),
    case("fill-wrong-element", "test_bug", "search › finds by keyword", "tests/search.spec.ts",
         "Error: locator.fill: Error: Element is not an <input>, <textarea> or [contenteditable] element\nCall log:\n  - waiting for locator('.search-box')\n  -   locator resolved to <div class=\"search-box\">…</div>",
         "    at /repo/tests/search.spec.ts:8:40",
         history("fpppppppppppppppppp", commit_split=1),
         note="The class moved from the input to its wrapper; the selector is stale."),
    case("hardcoded-date", "test_bug", "orders › shows today's date on the receipt", "tests/receipt.spec.ts",
         "Error: expect(locator).toHaveText(expected) failed\n\nLocator: getByTestId('receipt-date')\nExpected: \"Nov 30, 2026\"\nReceived: \"Dec 1, 2026\"",
         "    at /repo/tests/receipt.spec.ts:19:47",
         history("fpppppppppppppppppp"),
         note="The expected value is a hard-coded date; the app prints today's. Started failing at midnight with no deploy."),
    # ---- flaky_timing: passes and fails on the same code.
    case("cart-count-race", "flaky_timing", "cart › adds five items", "tests/cart.spec.ts",
         "Error: expect(locator).toHaveCount(expected) failed\n\nLocator: getByTestId('cart-line')\nExpected: 5\nReceived: 4\nTimeout: 5000ms",
         "    at /repo/tests/cart.spec.ts:44:39",
         history("pkpfppkpfpkpppkfpppp"),
         note="The fifth add sometimes lands after the check; same commit passes and fails."),
    case("wait-for-response", "flaky_timing", "reports › exports CSV", "tests/reports.spec.ts",
         "TimeoutError: page.waitForResponse: Timeout 10000ms exceeded while waiting for event \"response\"",
         "    at /repo/tests/reports.spec.ts:31:28",
         history("ppkppfpppkpppfppkppp"),
         note="The export sometimes takes longer than the fixed 10 s; intermittent."),
    case("element-not-stable", "flaky_timing", "menu › opens account menu", "tests/menu.spec.ts",
         "Error: locator.click: Test timeout of 30000ms exceeded.\nCall log:\n  - waiting for getByRole('button', { name: 'Account' })\n  - element is not stable - waiting...\n  - retrying click action, attempt #57",
         "    at /repo/tests/menu.spec.ts:12:51",
         history("pkppppkpfpppkppppkpp"),
         note="An animation keeps the button moving; passes on retry most of the time."),
    case("outside-viewport", "flaky_timing", "footer › opens contact form", "tests/footer.spec.ts",
         "Error: locator.click: Element is outside of the viewport\nCall log:\n  - waiting for getByRole('link', { name: 'Contact' })\n  - scrolling into view if needed\n  - done scrolling",
         "    at /repo/tests/footer.spec.ts:9:44",
         history("ppkpppppkpfppppkpppp"),
         note="Lazy-loaded content shifts the footer during the scroll; intermittent."),
    # ---- app_bug: the application changed behaviour.
    case("wrong-total", "app_bug", "checkout › applies the 5% discount", "tests/checkout.spec.ts",
         "Error: expect(locator).toHaveText(expected) failed\n\nLocator: getByTestId('order-total')\nExpected: \"Total: $42.00\"\nReceived: \"Total: $40.00\"",
         "    at /repo/tests/checkout.spec.ts:66:46",
         history("fffppppppppppppppppp", commit_split=3),
         note="Discount now applied twice since one commit; every run since fails identically."),
    case("undefined-map", "app_bug", "products › lists categories", "tests/products.spec.ts",
         f"Error: page error: TypeError: Cannot read properties of undefined (reading 'map')\n    at CategoryList ({APP}/assets/index-3f2a9c.js:1:20331)",
         "    at /repo/tests/products.spec.ts:14:5",
         history("ffpppppppppppppppppp", commit_split=2),
         note="A front-end crash in the app bundle after a deploy."),
    case("redirect-to-error", "app_bug", "checkout › lands on the order page", "tests/checkout.spec.ts",
         f"Error: expect(page).toHaveURL(expected) failed\n\nExpected pattern: /\\/orders\\/\\d+/\nReceived string:  \"{APP}/checkout?error=payment_method_missing\"",
         "    at /repo/tests/checkout.spec.ts:88:24",
         history("ffffpppppppppppppppp", commit_split=4),
         note="The app rejects a saved card it used to accept; started at a commit, all runs since."),
    case("route-404", "app_bug", "cart api › reads the cart", "tests/api/cart.spec.ts",
         "Error: expect(received).toBe(expected) // Object.is equality\n\nExpected: 200\nReceived: 404\n  GET /api/v2/cart",
         "    at /repo/tests/api/cart.spec.ts:7:31",
         history("fffpppppppppppppppp", commit_split=3),
         note="A route was removed in a refactor; the test calls it correctly per the spec."),
    # ---- env_infra: the environment or the runner is broken.
    case("connection-refused", "env_infra", "login › signs in", "tests/login.spec.ts",
         f"Error: page.goto: net::ERR_CONNECTION_REFUSED at {APP}/login\nCall log:\n  - navigating to \"{APP}/login\", waiting until \"load\"",
         "    at /repo/tests/login.spec.ts:6:16",
         history("fpppppppppppppppppp"), attempts=3,
         note="Staging is down; every attempt fails at navigation in under a second."),
    case("browser-missing", "env_infra", "home › renders hero", "tests/home.spec.ts",
         "Error: browserType.launch: Executable doesn't exist at /ms-playwright/chromium-1187/chrome-linux/chrome\n╔═════════════════════════════════════════════════════╗\n║ Looks like Playwright was just installed or updated. ║\n║ Please run the following command to download new browsers: npx playwright install ║",
         "    at /repo/tests/home.spec.ts:1:1",
         history("fpppppppppppppppppp"), attempts=1, attempt_ms=40,
         note="The CI image lacks the browser build Playwright expects."),
    case("cert-expired", "env_infra", "account › opens settings", "tests/account.spec.ts",
         f"Error: page.goto: net::ERR_CERT_DATE_INVALID at {APP}/account",
         "    at /repo/tests/account.spec.ts:4:14",
         history("ffpppppppppppppppppp"), attempts=2, attempt_ms=300,
         note="Staging's certificate expired."),
    case("runner-oom", "env_infra", "reports › renders the yearly chart", "tests/reports.spec.ts",
         "Error: worker process exited unexpectedly (code=137, signal=null)",
         "",
         history("fppppppppppppppppppp"), attempts=1, attempt_ms=41000,
         note="Exit 137: the CI runner killed the worker for memory."),
    # ---- env_data: the data or account the test relies on is wrong in that environment.
    case("product-deleted", "env_data", "catalog › shows the wireless mouse", "tests/catalog.spec.ts",
         "Error: expect(locator).toBeVisible() failed\n\nLocator: getByText('Wireless Mouse M185')\nExpected: visible\nReceived: <element(s) not found>\nTimeout: 5000ms",
         "    at /repo/tests/catalog.spec.ts:16:52",
         history("ffpppppppppppppppppp", envs="ssdsdsdsssssssssssss"),
         note="The product was removed from staging's catalog; the same commit passes on dev."),
    case("email-taken", "env_data", "signup › creates an account", "tests/signup.spec.ts",
         "Error: expect(locator).toBeHidden() failed\n\nLocator: getByRole('alert')\nReceived: visible — \"This email is already registered\"",
         "    at /repo/tests/signup.spec.ts:21:37",
         history("fppppppppppppppppppp"),
         note="The test uses a fixed email that a previous, interrupted run left behind."),
    case("cart-not-empty", "env_data", "cart › starts empty for a new session", "tests/cart.spec.ts",
         "Error: expect(locator).toHaveCount(expected) failed\n\nLocator: getByTestId('cart-line')\nExpected: 0\nReceived: 3",
         "    at /repo/tests/cart.spec.ts:5:38",
         history("ffppppppppppppppppp", envs="ssdsdssssssssssssss"),
         note="The shared staging test account still holds items from another suite; dev passes."),
    case("account-locked", "env_data", "login › signs in as the QA buyer", "tests/login.spec.ts",
         "Error: expect(page).toHaveURL(expected) failed\n\nExpected string: \"/dashboard\"\nReceived string: \"/login?reason=locked\"",
         "    at /repo/tests/login.spec.ts:15:22",
         history("fffpppppppppppppppp"),
         note="Too many failed logins from another job locked the shared test account."),
    # ---- dependency_external: a third party the app depends on failed.
    case("tag-manager-hang", "dependency_external", "home › loads", "tests/home.spec.ts",
         f"Error: page.goto: Timeout 30000ms exceeded.\nCall log:\n  - navigating to \"{APP}/\", waiting until \"load\"\n  - pending request: https://www.googletagmanager.com/gtm.js?id=GTM-XXXX",
         "    at /repo/tests/home.spec.ts:3:14",
         history("ffpppppppppppppppppp"),
         note="A third-party script never finishes loading, so 'load' never fires."),
    case("maps-rate-limited", "dependency_external", "stores › shows the nearest store", "tests/stores.spec.ts",
         "Error: expect(locator).toBeVisible() failed\n\nLocator: getByTestId('store-map')\nReceived: <element(s) not found>\n  console: Google Maps JavaScript API error: OverQuotaMapError (429 Too Many Requests)",
         "    at /repo/tests/stores.spec.ts:10:45",
         history("fpppppppppppppppppp"),
         note="The maps provider rate-limited the shared key."),
    case("captcha-changed", "dependency_external", "contact › sends the form", "tests/contact.spec.ts",
         "Error: locator.click: Timeout 30000ms exceeded.\nCall log:\n  - waiting for frameLocator('iframe[title=\"reCAPTCHA\"]').getByRole('checkbox')",
         "    at /repo/tests/contact.spec.ts:18:71",
         history("fffpppppppppppppppp"),
         note="The CAPTCHA provider changed its widget; nothing changed in the app or test."),
    # ---- unknown: not enough to say.
    case("target-closed-once", "unknown", "profile › uploads an avatar", "tests/profile.spec.ts",
         "Error: Protocol error (Target.setAutoAttach): Target closed",
         "    at /repo/tests/profile.spec.ts:27:19",
         history("pppppppppppppppppppp"), attempts=1,
         note="A single browser crash with a clean history."),
    case("new-test-timeout", "unknown", "wishlist › shares a list", "tests/wishlist.spec.ts",
         "Test timeout of 60000ms exceeded.",
         "",
         [], attempts=2, attempt_ms=60000,
         note="A brand-new test with no history and no detail beyond the timeout."),
]

CASES = _smoke.CASES + NEW

if __name__ == "__main__":
    write(CASES, Path(__file__).with_name("failures.jsonl"))
