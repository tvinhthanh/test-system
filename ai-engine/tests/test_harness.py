"""The harness against a scripted OpenAI-compatible server: the agent loop,
the server's refusals, and the scores. No model, no network beyond loopback."""

from __future__ import annotations

import json
import math
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

from atp_ai import bench, compare, contract, score
from atp_ai.metrics import accuracy, bootstrap_ci, calibration, macro_f1, percentile
from atp_ai.replay import Endpoint, go_json, replay

ROOT = Path(__file__).resolve().parent.parent
CONTRACT = contract.load()
CASES = bench.load_cases(ROOT / "datasets" / "smoke" / "failures.jsonl")


def answer(action="finish", tool="", category="test_bug", source="failure_context"):
    return {
        "action": action, "tool": tool, "category": category, "confidence": 0.7,
        "evidence": [{"source": source, "fact": "the selector stopped matching"}],
        "suggestedAction": "Update the selector.",
    }


class Scripted:
    """A local server answering /chat/completions from a list, recording requests."""

    def __init__(self, replies):
        self.replies = list(replies)
        self.requests = []
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):  # noqa: N802
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                outer.requests.append(body)
                reply = outer.replies.pop(0)
                content = reply if isinstance(reply, str) else json.dumps(reply)
                data = json.dumps({
                    "choices": [{"message": {"content": content}}],
                    "usage": {"prompt_tokens": 900, "completion_tokens": 60},
                }).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, *args):
                pass

        self.server = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.endpoint = Endpoint(f"http://127.0.0.1:{self.server.server_port}/v1", "test-model")

    def close(self):
        self.server.shutdown()


class ContractTest(unittest.TestCase):
    def test_contract_file_is_the_agents(self):
        self.assertEqual(CONTRACT.prompt_version, "investigation-v2")
        self.assertEqual(CONTRACT.tools["similar_failures"], "similar")
        self.assertEqual(CONTRACT.composite["similar"]["similarMeaning"], "semanticFailures")
        self.assertEqual(CONTRACT.max_turns, 4)
        self.assertIn("stable_history", CONTRACT.tools)
        self.assertEqual(len(CONTRACT.categories), 7)

    def test_validate(self):
        self.assertEqual(contract.validate(answer(), CONTRACT.schema), [])
        bad = answer(category="cosmic_rays")
        bad["extra"] = 1
        bad["confidence"] = 1.5
        problems = " ".join(contract.validate(bad, CONTRACT.schema))
        for want in ("cosmic_rays", "extra", "above 1"):
            self.assertIn(want, problems)
        missing = answer()
        del missing["tool"]
        self.assertIn("$.tool: required", contract.validate(missing, CONTRACT.schema))

    def test_composite_tool_answer(self):
        from atp_ai.replay import tool_answer
        ev = {"similarFailures": [{"category": "test_bug"}]}
        self.assertEqual(tool_answer(ev, "similar", CONTRACT), {"sameError": [{"category": "test_bug"}], "similarMeaning": []})
        self.assertEqual(tool_answer(ev, "stableHistory", CONTRACT), [])

    def test_go_json(self):
        self.assertEqual(go_json({"b": "<a&b>", "a": "ổ"}), '{"a":"ổ","b":"\\u003ca\\u0026b\\u003e"}')

    def test_smoke_cases(self):
        self.assertEqual(len(CASES), 8)
        for c in CASES:
            self.assertEqual(c["label"], "synthetic")
            self.assertIn(c["expected"], CONTRACT.categories)
            self.assertIn("failureContext", c["evidence"])


class ReplayTest(unittest.TestCase):
    def run_case(self, replies):
        s = Scripted(replies)
        self.addCleanup(s.close)
        return replay(CASES[0], CONTRACT, s.endpoint), s

    def test_tool_then_finish(self):
        out, s = self.run_case([answer("call_tool", "stable_history"), answer(source="stable_history")])
        self.assertEqual((out.status, out.category, len(out.turns)), ("done", "test_bug", 2))
        first, second = (json.loads(r["messages"][1]["content"]) for r in s.requests)
        self.assertEqual(list(first["observations"]), ["failure_context"])
        self.assertEqual(sorted(second["observations"]), ["failure_context", "stable_history"])
        self.assertEqual(second["observations"]["stable_history"], CASES[0]["evidence"]["stableHistory"])
        req = s.requests[0]
        self.assertEqual(req["response_format"]["json_schema"]["schema"], CONTRACT.schema)
        self.assertEqual((req["max_tokens"], req["messages"][0]["content"]), (2000, CONTRACT.system))

    def test_invented_source_is_refused(self):
        out, _ = self.run_case([answer(source="stable_history")])
        self.assertEqual((out.status, out.reason), ("error", "invented_source"))

    def test_not_json_and_bad_shape(self):
        self.assertEqual(self.run_case(["sure! here is"])[0].reason, "not_json")
        self.assertEqual(self.run_case([answer(category="cosmic_rays")])[0].reason, "schema")

    def test_turn_limit(self):
        out, _ = self.run_case([answer("call_tool", "triage_history")] * 4)
        self.assertEqual((out.reason, len(out.turns)), ("turn_limit", 4))

    def test_unreachable_endpoint(self):
        out = replay(CASES[0], CONTRACT, Endpoint("http://127.0.0.1:9/v1", "m", timeout=2))
        self.assertEqual(out.reason, "http")


class MetricsTest(unittest.TestCase):
    def test_scores(self):
        gold = ["a", "a", "b", "c"]
        pred = ["a", "b", "b", ""]
        self.assertAlmostEqual(accuracy(gold, pred), 0.5)
        # F1: a = 2/3, b = 2/3, c = 0
        self.assertAlmostEqual(macro_f1(gold, pred), 4 / 9)
        self.assertEqual(percentile([5, 1, 3, 2, 4], 50), 3)
        self.assertEqual(percentile([5, 1, 3, 2, 4], 95), 5)
        self.assertTrue(math.isnan(percentile([], 50)))
        low, high = bootstrap_ci(gold, pred)
        self.assertLessEqual(low, macro_f1(gold, pred))
        self.assertGreaterEqual(high, macro_f1(gold, pred))

    def test_calibration(self):
        # Says 0.9, right 9 times in 10: calibrated. Says 0.9, right half the time: not.
        good = calibration([0.9] * 10, [True] * 9 + [False])
        self.assertAlmostEqual(good["ece"], 0.0, places=6)
        bad = calibration([0.9] * 10, [True] * 5 + [False] * 5)
        self.assertAlmostEqual(bad["ece"], 0.4, places=6)
        self.assertAlmostEqual(bad["brier"], (5 * 0.01 + 5 * 0.81) / 10)
        self.assertEqual(sum(b["n"] for b in bad["bins"]), 10)
        edge = calibration([1.0, 0.0], [True, False])
        self.assertEqual((edge["ece"], edge["brier"]), (0.0, 0.0))
        self.assertTrue(math.isnan(calibration([], [])["ece"]))

    def test_bench_end_to_end(self):
        s = Scripted([answer(category=c["expected"]) for c in CASES])
        self.addCleanup(s.close)
        out = ROOT / "results" / "_test"
        code = bench.main(["--base-url", s.endpoint.base_url, "--model", "test-model", "--out", str(out),
                           "--cases", str(ROOT / "datasets" / "smoke" / "failures.jsonl")])
        self.assertEqual(code, 0)
        report = json.loads(sorted(out.glob("E03-test-model-*.json"))[-1].read_text(encoding="utf-8"))
        for f in out.glob("*.json"):
            f.unlink()
        out.rmdir()
        self.assertEqual((report["summary"]["done"], report["summary"]["accuracy"]), (8, 1.0))
        self.assertEqual(report["summary"]["completionTokensPerSecond"] > 0, True)
        self.assertEqual(report["datasetLabels"], ["synthetic"])
        self.assertEqual(report["summary"]["confusion"]["test_bug"], {"test_bug": 2})


SYNTHETIC = bench.load_cases(ROOT / "datasets" / "synthetic-v0" / "failures.jsonl")


class ScoreTest(unittest.TestCase):
    def test_synthetic_v0(self):
        self.assertGreaterEqual(len(SYNTHETIC), 30)
        self.assertEqual({c["expected"] for c in SYNTHETIC}, set(CONTRACT.categories))
        self.assertTrue(all(c["label"] == "synthetic" and c["note"] for c in SYNTHETIC))
        self.assertTrue({c["id"] for c in CASES} <= {c["id"] for c in SYNTHETIC})
        statuses = {h["status"] for c in SYNTHETIC for h in c["evidence"]["stableHistory"]}
        self.assertLessEqual(statuses, {"passed", "failed", "flaky_pass", "timed_out"})

    def test_missing_and_failed_predictions_are_errors(self):
        cases = SYNTHETIC[:3]
        preds = [
            {"id": cases[0]["id"], "status": "done", "category": cases[0]["expected"], "confidence": 0.6},
            {"id": cases[1]["id"], "status": "error", "error": "bad evidence"},
        ]
        out = score.outcomes_from(cases, preds)
        self.assertEqual([o.status for o in out], ["done", "error", "error"])
        self.assertEqual([o.reason for o in out[1:]], ["producer", "missing"])
        s = bench.summarize(cases, out)
        self.assertAlmostEqual(s["accuracy"], 1 / 3)
        with self.assertRaises(ValueError):
            score.outcomes_from(cases, preds + preds[:1])

    def test_compare_table(self):
        s = bench.summarize(CASES, [score.outcomes_from(CASES, [])[0]])
        text = compare.table([{"experiment": "E01", "model": "rules-v1", "datasetLabels": ["synthetic"], "summary": s, "cases": "x"}])
        self.assertIn("| E01 | `rules-v1` | synthetic | 1 |", text)
        self.assertIn("không phải chất lượng", text)


if __name__ == "__main__":
    unittest.main()
