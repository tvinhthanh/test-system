"""The measurement summary: one page from whatever reports a server run left."""

from __future__ import annotations

import json
import tempfile
import unittest
from pathlib import Path

from atp_ai import bench, summary
from atp_ai.replay import Outcome

ROOT = Path(__file__).resolve().parent.parent

TRY = """>>> answer text
total duration:       4.1s
load duration:        1.2s
prompt eval count:    40 token(s)
prompt eval rate:     210.5 tokens/s
eval count:           58 token(s)
eval rate:            31.2 tokens/s
"""


class SummaryTest(unittest.TestCase):
    def test_full_page(self):
        cases = bench.load_cases(ROOT / "datasets" / "smoke" / "failures.jsonl")
        outcomes = [Outcome(case_id=c["id"], status="done", category=c["expected"], confidence=0.7) for c in cases]
        report = {"experiment": "E03", "model": "llama3.2:3b", "datasetLabels": ["synthetic"], "cases": "x",
                  "summary": bench.summarize(cases, outcomes)}
        retr = {"model": "bge-m3", "results": {
            "text": {"queries": 34, "recall@5": 0.63, "mrr": 0.6, "p@1": 0.41},
            "vector": {"queries": 34, "recall@5": 0.8, "mrr": 0.77, "p@1": 0.6, "embedSecondsPerDoc": 0.05},
        }}
        with tempfile.TemporaryDirectory() as d:
            res = Path(d)
            (res / "E03-llama3.2_3b-x.json").write_text(json.dumps(report), encoding="utf-8")
            (res / "retrieval-bge-m3-x.json").write_text(json.dumps(retr), encoding="utf-8")
            page = summary.build(res, status="NAME ID SIZE\nllama3.2:3b abc 2.0 GB", try_text=TRY)
        for want in ("## Máy và model", "llama3.2:3b abc", "eval rate:            31.2 tokens/s",
                     "| E03 | `llama3.2:3b` |", "| vector | 34 | 0.80 | 0.77 | 0.60 | embed 50 ms/doc |", "không phải chất lượng"):
            self.assertIn(want, page)
        self.assertNotIn(">>> answer text", page)

    def test_empty_results_say_so(self):
        with tempfile.TemporaryDirectory() as d:
            page = summary.build(Path(d))
        self.assertIn("Không thấy báo cáo", page)


if __name__ == "__main__":
    unittest.main()
