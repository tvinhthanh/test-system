"""Builds failures.jsonl: eight hand-written failures, one or two per
category, in the shape query.InvestigationEvidence gives the agent.

SYNTHETIC. These check that a model can run the agent at all (week 1 of
ADR-002); they are not the golden set and their scores are never reported
as quality. Rebuild with: python datasets/smoke/build.py
"""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from atp_ai.casegen import case, history, write  # noqa: E402

CASES = [
    case("checkout-locator-renamed", "test_bug", "checkout › pays with saved card", "tests/checkout.spec.ts",
         "TimeoutError: locator.click: Timeout 30000ms exceeded.\nCall log:\n  - waiting for getByTestId('checkout-btn')",
         "    at /repo/tests/checkout.spec.ts:41:52",
         history("fffppppppppppppppppp", commit_split=3),
         note="The selector stopped matching at one commit and never again; every run since fails the same way."),
    case("login-flaky-visibility", "flaky_timing", "auth › shows dashboard after login", "tests/auth.spec.ts",
         "Error: expect(locator).toBeVisible() failed\nLocator: getByRole('heading', { name: 'Dashboard' })\nTimeout: 5000ms",
         "    at /repo/tests/auth.spec.ts:18:61",
         history("pkpfpkppfpkpppfpkppp"),
         note="Passes and fails on the same commit; often passes on retry."),
    case("orders-api-500", "app_bug", "orders › lists the last 10 orders", "tests/orders.spec.ts",
         "Error: expect(received).toBe(expected)\nExpected: 200\nReceived: 500\n  GET /api/orders?limit=10 → 500 Internal Server Error: column \"created_on\" does not exist",
         "    at /repo/tests/orders.spec.ts:27:36",
         history("ffffpppppppppppppppp", commit_split=4),
         note="Server error from the app itself, starting at a commit."),
    case("buyer-account-missing", "env_data", "cart › buyer sees saved address", "tests/cart.spec.ts",
         "Error: login fixture: user qa-buyer@example.com not found (404 from POST /api/session)",
         "    at loginAs (/repo/tests/fixtures.ts:12:11)\n    at /repo/tests/cart.spec.ts:9:3",
         history("ffpppppppppppppppppp"), env="staging",
         note="The seeded test account is gone from staging; code unchanged."),
    case("staging-dns-down", "env_infra", "home › renders hero", "tests/home.spec.ts",
         "Error: page.goto: net::ERR_NAME_NOT_RESOLVED at https://staging.shop.test/",
         "    at /repo/tests/home.spec.ts:5:14",
         history("fppppppppppppppppppp"), attempts=3,
         note="The environment's host does not resolve; every attempt fails at navigation."),
    case("payments-provider-503", "dependency_external", "checkout › card payment succeeds", "tests/payments.spec.ts",
         "Error: expect(locator).toHaveText(expected) failed\nExpected: \"Payment complete\"\nReceived: \"Payment provider unavailable (503 from api.payments.example)\"",
         "    at /repo/tests/payments.spec.ts:33:44",
         history("ffpppppppppppppppppp"),
         note="A third-party API answered 503; the app reports it correctly."),
    case("title-copy-changed", "test_bug", "home › has the right title", "tests/home.spec.ts",
         "Error: expect(page).toHaveTitle(expected) failed\nExpected: \"Shop – Home\"\nReceived: \"Shop | Home\"",
         "    at /repo/tests/home.spec.ts:11:22",
         history("ffpppppppppppppppppp", commit_split=2),
         decisions=[{"type": "HYPOTHESIS_ACCEPTED", "category": "test_bug", "occurredAt": "2026-10-02T09:00:00Z"}],
         note="Intended copy change; the assertion is out of date. A similar decision exists in triage history."),
    case("browser-closed-once", "unknown", "search › filters by price", "tests/search.spec.ts",
         "Error: Target page, context or browser has been closed",
         "    at /repo/tests/search.spec.ts:22:18",
         history("pppppppppppppppppppp"), attempts=1,
         note="One crash with no pattern and no history of failure: not enough to say more than unknown."),
]

if __name__ == "__main__":
    write(CASES, Path(__file__).with_name("failures.jsonl"))
