"""Builds failures.jsonl for the retrieval evaluation (QĐ-20 week 6,
ADR-002 §3.3): failures grouped by `cause`. A good retriever, given one
failure, ranks the others of the same cause first.

SYNTHETIC and hand-written. Within a cause the wording, test, file and
numbers differ on purpose (the case for vectors); some causes share a
selector or an error code across very different messages (the case for
full text); and some causes look alike on the surface but are not the same
(timeouts from a dead host vs. from an animation; 404 of a removed route
vs. 404 of a missing product) — the traps both methods can fall into.

Rebuild with: python datasets/retrieval-v0/build.py
"""

from __future__ import annotations

import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
from atp_ai.casegen import case, write  # noqa: E402

APP = "https://staging.shop.test"


def f(cid, cause, category, title, file, message, stack=""):
    c = case(cid, category, title, file, message, stack or f"    at /repo/{file}:10:5", [])
    c["cause"] = cause
    return c


CASES = [
    # checkout button renamed: same selector, different actions and tests
    f("btn-1", "checkout-btn-renamed", "test_bug", "checkout › pays with card", "tests/checkout.spec.ts",
      "TimeoutError: locator.click: Timeout 30000ms exceeded.\nCall log:\n  - waiting for getByTestId('checkout-btn')"),
    f("btn-2", "checkout-btn-renamed", "test_bug", "cart › proceeds to payment", "tests/cart.spec.ts",
      "Error: expect(locator).toBeEnabled() failed\nLocator: getByTestId('checkout-btn')\nReceived: <element(s) not found>"),
    f("btn-3", "checkout-btn-renamed", "test_bug", "promo › applies code then checks out", "tests/promo.spec.ts",
      "Error: locator.hover: Timeout 15000ms exceeded.\n  - waiting for getByTestId('checkout-btn')"),
    # staging host down: every navigation fails, different pages and wording
    f("down-1", "staging-down", "env_infra", "login › signs in", "tests/login.spec.ts",
      f"Error: page.goto: net::ERR_CONNECTION_REFUSED at {APP}/login"),
    f("down-2", "staging-down", "env_infra", "home › renders hero", "tests/home.spec.ts",
      f"Error: apiRequestContext.get: connect ECONNREFUSED 10.0.4.12:443\n  GET {APP}/api/health"),
    f("down-3", "staging-down", "env_infra", "search › finds by keyword", "tests/search.spec.ts",
      f"Error: page.goto: net::ERR_CONNECTION_RESET at {APP}/search?q=mouse"),
    f("down-4", "staging-down", "env_infra", "account › opens settings", "tests/account.spec.ts",
      "Error: browserContext.newPage: Target page, context or browser has been closed\n  (after: socket hang up on staging)"),
    # discount applied twice: different totals, pages and assertion styles
    f("disc-1", "double-discount", "app_bug", "checkout › applies 5% discount", "tests/checkout.spec.ts",
      "Error: expect(locator).toHaveText(expected) failed\nExpected: \"Total: $42.00\"\nReceived: \"Total: $39.90\""),
    f("disc-2", "double-discount", "app_bug", "cart › shows the discounted subtotal", "tests/cart.spec.ts",
      "Error: expect(received).toBe(expected)\nExpected: 95\nReceived: 90.25\n  at subtotal after promo SPRING5"),
    f("disc-3", "double-discount", "app_bug", "invoice › prints the paid amount", "tests/invoice.spec.ts",
      "AssertionError: invoice amount mismatch: expected 118.75, got 112.81 (promo applied)"),
    # shared QA account locked
    f("lock-1", "qa-account-locked", "env_data", "login › signs in as the QA buyer", "tests/login.spec.ts",
      "Error: expect(page).toHaveURL(expected) failed\nExpected string: \"/dashboard\"\nReceived string: \"/login?reason=locked\""),
    f("lock-2", "qa-account-locked", "env_data", "orders › lists past orders", "tests/orders.spec.ts",
      "Error: login fixture: POST /api/session answered 423 Locked for qa-buyer@example.com"),
    f("lock-3", "qa-account-locked", "env_data", "wishlist › keeps items", "tests/wishlist.spec.ts",
      "Error: expect(locator).toBeVisible() failed\nLocator: getByRole('alert')\nReceived: \"Your account is temporarily locked\""),
    # maps provider over quota
    f("maps-1", "maps-quota", "dependency_external", "stores › shows the nearest store", "tests/stores.spec.ts",
      "Error: expect(locator).toBeVisible() failed\nLocator: getByTestId('store-map')\n  console: Google Maps JavaScript API error: OverQuotaMapError"),
    f("maps-2", "maps-quota", "dependency_external", "checkout › picks up in store", "tests/pickup.spec.ts",
      "Error: response from maps.googleapis.com/maps/api/geocode/json: 429 Too Many Requests"),
    f("maps-3", "maps-quota", "dependency_external", "contact › shows the office map", "tests/contact.spec.ts",
      "Error: page error: You have exceeded your request quota for this API (maps)"),
    # animation makes buttons unstable (flaky)
    f("anim-1", "menu-animation", "flaky_timing", "menu › opens account menu", "tests/menu.spec.ts",
      "Error: locator.click: Test timeout of 30000ms exceeded.\n  - element is not stable - waiting...\n  - retrying click action, attempt #57"),
    f("anim-2", "menu-animation", "flaky_timing", "menu › opens language picker", "tests/menu.spec.ts",
      "Error: locator.click: Timeout 10000ms exceeded.\n  - waiting for element to be stable\n  - element is not stable"),
    f("anim-3", "menu-animation", "flaky_timing", "header › opens the cart drawer", "tests/header.spec.ts",
      "Error: locator.click: element is outside of the viewport while the drawer slides in; retrying"),
    # route removed in an API refactor
    f("route-1", "cart-route-removed", "app_bug", "cart api › reads the cart", "tests/api/cart.spec.ts",
      "Error: expect(received).toBe(expected)\nExpected: 200\nReceived: 404\n  GET /api/v2/cart"),
    f("route-2", "cart-route-removed", "app_bug", "cart › restores a saved cart", "tests/cart.spec.ts",
      "Error: page error: Failed to load resource: the server responded with a status of 404 (/api/v2/cart/restore)"),
    f("route-3", "cart-route-removed", "app_bug", "badge › shows the item count", "tests/badge.spec.ts",
      "TypeError: Cannot read properties of undefined (reading 'items') — response of GET /api/v2/cart was Not Found"),
    # product removed from staging catalog (a 404 too: trap with the route group)
    f("prod-1", "product-removed", "env_data", "catalog › shows the wireless mouse", "tests/catalog.spec.ts",
      "Error: expect(locator).toBeVisible() failed\nLocator: getByText('Wireless Mouse M185')\nReceived: <element(s) not found>"),
    f("prod-2", "product-removed", "env_data", "product › opens the M185 page", "tests/product.spec.ts",
      f"Error: expect(page).toHaveTitle(expected) failed\nExpected: \"Wireless Mouse M185\"\nReceived: \"Page not found\" ({APP}/p/m185 404)"),
    f("prod-3", "product-removed", "env_data", "cart › adds the mouse", "tests/cart.spec.ts",
      "Error: seed lookup: no product with sku M185 in staging"),
    # certificate expired
    f("cert-1", "cert-expired", "env_infra", "account › opens settings", "tests/account.spec.ts",
      f"Error: page.goto: net::ERR_CERT_DATE_INVALID at {APP}/account"),
    f("cert-2", "cert-expired", "env_infra", "api › health is green", "tests/api/health.spec.ts",
      "Error: apiRequestContext.get: certificate has expired\n  GET https://staging.shop.test/api/health"),
    f("cert-3", "cert-expired", "env_infra", "home › loads", "tests/home.spec.ts",
      "Error: page.goto: net::ERR_CERT_DATE_INVALID — NET::ERR_CERT_DATE_INVALID shown instead of the page"),
    # hard-coded dates in tests
    f("date-1", "hardcoded-date", "test_bug", "receipt › shows today's date", "tests/receipt.spec.ts",
      "Error: expect(locator).toHaveText(expected) failed\nExpected: \"Nov 30, 2026\"\nReceived: \"Dec 1, 2026\""),
    f("date-2", "hardcoded-date", "test_bug", "orders › filters this month", "tests/orders.spec.ts",
      "Error: expect(locator).toHaveCount(expected) failed\nExpected: 4\nReceived: 0\n  filter month=2026-11 hard-coded"),
    f("date-3", "hardcoded-date", "test_bug", "promo › code valid until the end of the month", "tests/promo.spec.ts",
      "Error: expect(locator).toBeHidden() failed\nLocator: getByText('Code expired')\n  (test pins validUntil: '2026-11-30')"),
    # CI runner out of memory
    f("oom-1", "runner-oom", "env_infra", "reports › renders the yearly chart", "tests/reports.spec.ts",
      "Error: worker process exited unexpectedly (code=137, signal=null)"),
    f("oom-2", "runner-oom", "env_infra", "export › builds the CSV", "tests/export.spec.ts",
      "Error: Target crashed — browser process was killed by the OOM killer"),
    f("oom-3", "runner-oom", "env_infra", "dashboard › loads 1000 rows", "tests/dashboard.spec.ts",
      "FATAL ERROR: Reached heap limit Allocation failed - JavaScript heap out of memory"),
]

if __name__ == "__main__":
    write(CASES, Path(__file__).with_name("failures.jsonl"))
