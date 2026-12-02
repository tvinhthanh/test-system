"""The retrieval evaluation: tokenizer, BM25, fusion, metrics, and the
committed retrieval set with its documents."""

from __future__ import annotations

import json
import unittest
from pathlib import Path

from atp_ai import bench, retrieval

ROOT = Path(__file__).resolve().parent.parent
SET = ROOT / "datasets" / "retrieval-v0"


class RetrievalTest(unittest.TestCase):
    def test_tokens_keep_selectors_whole_and_split(self):
        t = retrieval.tokens("waiting for getByTestId('checkout-btn') at /repo/tests/a.spec.ts:#:#")
        for want in ("getbytestid", "checkout-btn", "checkout", "btn", "a.spec.ts", "spec"):
            self.assertIn(want, t)

    def test_bm25_ranks_shared_rare_words_first(self):
        docs = {
            "q": "locator click timeout getbytestid checkout-btn",
            "same": "expect toBeEnabled getbytestid checkout-btn not found",
            "noise": "locator click timeout element not stable",
            "none": "certificate expired",
        }
        ranked = retrieval.BM25(docs).rank("q")
        self.assertEqual(ranked[0], "same")
        self.assertNotIn("none", ranked)
        self.assertNotIn("q", ranked)

    def test_rrf_and_metrics(self):
        fused = retrieval.rrf(["a", "b", "c"], ["c", "d"])
        self.assertEqual(fused[0], "c")  # in both lists
        cause = {"q": "x", "a": "x", "b": "y", "c": "x"}
        m = retrieval.evaluate({"q": ["b", "a", "c"]}, cause, k=2)
        self.assertEqual(m["queries"], 1)
        self.assertAlmostEqual(m["recall@2"], 0.5)  # a of {a, c} in the first 2
        self.assertAlmostEqual(m["mrr"], 0.5)
        self.assertEqual(m["p@1"], 0.0)

    def test_rerank_list_orders_by_tei_scores(self):
        import threading
        from http.server import BaseHTTPRequestHandler, HTTPServer

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):  # noqa: N802
                body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                scores = [{"index": i, "score": 0.9 if "match" in t else 0.1} for i, t in enumerate(body["texts"])]
                data = json.dumps(sorted(scores, key=lambda s: -s["score"])).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, *args):
                pass

        srv = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        self.addCleanup(srv.shutdown)
        docs = {"a": "no", "b": "a match", "c": "nope"}
        got = retrieval.rerank_list(f"http://127.0.0.1:{srv.server_port}", "q", ["a", "b", "c"], docs)
        self.assertEqual(got[0], "b")

    def test_error_key_matches_identical_first_lines(self):
        a = "test: t\nerror: Error: page.goto: net::ERR_X at https://h/\nstack:"
        b = "test: u\nerror: error:   page.goto: net::err_x at https://h/\n"
        self.assertEqual(retrieval.error_key(a), retrieval.error_key(b))
        self.assertEqual(retrieval.exact_rank({"a": a, "b": b, "c": "error: other"}, "a"), ["b"])

    def test_retrieval_set(self):
        cases = bench.load_cases(SET / "failures.jsonl")
        causes = {}
        for c in cases:
            causes.setdefault(c["cause"], set()).add(c["expected"])
        self.assertGreaterEqual(len(causes), 10)
        for cause, cats in causes.items():
            self.assertEqual(len(cats), 1, f"{cause} mixes categories {cats}")
        docs = [json.loads(line) for line in (SET / "docs.jsonl").read_text(encoding="utf-8").splitlines()]
        self.assertEqual({d["id"] for d in docs}, {c["id"] for c in cases})
        self.assertTrue(all(d["text"] and "qa-buyer@example.com" not in d["text"] for d in docs))

    def test_text_only_end_to_end(self):
        out = ROOT / "results" / "_test_retrieval"
        code = retrieval.main(["--cases", str(SET / "failures.jsonl"), "--docs", str(SET / "docs.jsonl"), "--out", str(out)])
        self.assertEqual(code, 0)
        report = json.loads(next(out.glob("retrieval-*.json")).read_text(encoding="utf-8"))
        for f in out.glob("*.json"):
            f.unlink()
        out.rmdir()
        self.assertEqual(set(report["results"]), {"exact", "text"})
        self.assertGreater(report["results"]["text"]["mrr"], report["results"]["exact"]["mrr"])


if __name__ == "__main__":
    unittest.main()
