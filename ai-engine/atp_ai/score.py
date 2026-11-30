"""Score predictions made elsewhere — E01, the rule set, run by the Go
command backend/cmd/evalrules on the same cases:

    cd backend && go run ./cmd/evalrules ../ai-engine/datasets/synthetic-v0/failures.jsonl \\
        > ../ai-engine/results/rules.jsonl
    cd ../ai-engine && python -m atp_ai.score --experiment E01 \\
        --cases datasets/synthetic-v0/failures.jsonl --predictions results/rules.jsonl

A case with no prediction line counts as an error, so a crash in the
producer cannot raise the score.
"""

from __future__ import annotations

import argparse
import json
import platform
import sys
import time
from dataclasses import asdict
from pathlib import Path
from typing import Any

from .bench import dataset_labels, load_cases, summarize, write_report
from .replay import Outcome


def outcomes_from(cases: list[dict[str, Any]], predictions: list[dict[str, Any]]) -> list[Outcome]:
    by_id: dict[str, dict[str, Any]] = {}
    for p in predictions:
        if p.get("id") in by_id:
            raise ValueError(f"two predictions for case {p['id']}")
        by_id[p.get("id")] = p
    out = []
    for c in cases:
        p = by_id.get(c["id"])
        if p is None:
            out.append(Outcome(case_id=c["id"], status="error", reason="missing"))
        elif p.get("status") != "done":
            out.append(Outcome(case_id=c["id"], status="error", reason="producer", detail=str(p.get("error", ""))[:300]))
        else:
            out.append(Outcome(
                case_id=c["id"], status="done", category=p.get("category", ""),
                confidence=float(p.get("confidence") or 0), evidence=p.get("evidence") or [],
                suggested_action=p.get("suggestedAction", ""),
            ))
    return out


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="atp_ai.score", description="Score a predictions file against cases.")
    ap.add_argument("--experiment", required=True)
    ap.add_argument("--cases", type=Path, required=True)
    ap.add_argument("--predictions", type=Path, required=True, help="JSON Lines: id, status, category, confidence, evidence")
    ap.add_argument("--out", type=Path, default=Path("results"))
    args = ap.parse_args(argv)

    cases = load_cases(args.cases)
    preds = [json.loads(line) for line in args.predictions.read_text(encoding="utf-8").splitlines() if line.strip()]
    outcomes = outcomes_from(cases, preds)
    models = sorted({p.get("model", "?") for p in preds})
    summary = summarize(cases, outcomes)
    report = {
        "experiment": args.experiment,
        "datasetLabels": dataset_labels(cases),
        "model": ",".join(models),
        "cases": str(args.cases),
        "predictions": str(args.predictions),
        "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "python": platform.python_version(),
        "summary": summary,
        "outcomes": [asdict(o) for o in outcomes],
    }
    path = write_report(report, args.out)
    by_id = {c["id"]: c for c in cases}
    for o in outcomes:
        mark = o.category if o.status == "done" else f"ERROR {o.reason}"
        want = by_id[o.case_id].get("expected", "?")
        flag = "" if mark == want else "  <-- miss"
        print(f"{o.case_id:<28} {mark:<22} want {want:<20}{flag}")
    print(json.dumps({k: v for k, v in summary.items() if k != "confusion"}, indent=2))
    print(f"report: {path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
