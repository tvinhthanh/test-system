"""Week 1 of ADR-002: can a local model run the investigation agent, how
often does it break the contract, how long does it take, how fast does it
generate on this machine.

    python -m atp_ai.bench --base-url http://ollama:11434/v1 --model llama3.2:3b \\
        --cases datasets/smoke/failures.jsonl --out results/

On the server, ./server/atp.sh ai bench [model] runs this in a throwaway
container on the model server's network.
"""

from __future__ import annotations

import argparse
import json
import os
import platform
import sys
import time
from collections import Counter
from dataclasses import asdict
from pathlib import Path
from typing import Any

from . import contract as contract_mod
from .metrics import accuracy, bootstrap_ci, calibration, macro_f1, percentile
from .replay import Endpoint, Outcome, replay


def load_cases(path: Path) -> list[dict[str, Any]]:
    cases = []
    for n, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if line.strip():
            case = json.loads(line)
            if "id" not in case or "evidence" not in case:
                raise ValueError(f"{path}:{n}: a case needs id and evidence")
            cases.append(case)
    return cases


def summarize(cases: list[dict[str, Any]], outcomes: list[Outcome]) -> dict[str, Any]:
    by_id = {c["id"]: c for c in cases}
    done = [o for o in outcomes if o.status == "done"]
    labelled = [o for o in outcomes if by_id[o.case_id].get("expected")]
    gold = [by_id[o.case_id]["expected"] for o in labelled]
    pred = [o.category if o.status == "done" else "" for o in labelled]
    seconds = [o.seconds for o in done]
    turns = [t for o in outcomes for t in o.turns if t.completion_tokens and t.seconds > 0]
    low, high = bootstrap_ci(gold, pred)
    confusion: dict[str, dict[str, int]] = {}
    for g, p in zip(gold, pred, strict=True):
        row = confusion.setdefault(g, {})
        row[p or "error"] = row.get(p or "error", 0) + 1
    return {
        "cases": len(outcomes),
        "done": len(done),
        "doneRate": len(done) / len(outcomes) if outcomes else 0.0,
        "errors": dict(Counter(o.reason for o in outcomes if o.status != "done")),
        "labelled": len(labelled),
        "accuracy": accuracy(gold, pred),
        "macroF1": macro_f1(gold, pred),
        "macroF1CI95": [low, high],
        "secondsP50": percentile(seconds, 50),
        "secondsP95": percentile(seconds, 95),
        "turnsMean": sum(len(o.turns) for o in done) / len(done) if done else 0.0,
        # Generation speed including prompt processing: a floor, not Ollama's eval rate.
        "completionTokensPerSecond": (
            sum(t.completion_tokens for t in turns) / sum(t.seconds for t in turns) if turns else 0.0
        ),
        "promptTokensMax": max((t.prompt_tokens for o in outcomes for t in o.turns), default=0),
        # gold category -> predicted category ("error" when no hypothesis) -> count
        "confusion": confusion,
        # Stated confidence vs how often it was right, over labelled answers
        # that gave one (an error has no confidence to judge).
        "calibration": calibration(
            [o.confidence for o in labelled if o.status == "done"],
            [o.category == by_id[o.case_id]["expected"] for o in labelled if o.status == "done"],
        ),
    }


def dataset_labels(cases: list[dict[str, Any]]) -> list[str]:
    """Where the cases come from; "synthetic" scores are never quality (ADR-002 §3.1)."""
    return sorted({c.get("label", "unlabelled") for c in cases})


def write_report(report: dict[str, Any], out: Path) -> Path:
    out.mkdir(parents=True, exist_ok=True)
    name = "-".join(str(report[k]).replace("/", "_").replace(":", "_") for k in ("experiment", "model"))
    path = out / f"{name}-{report['at'].replace(':', '')}.json"
    path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8", newline="\n")
    return path


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="atp_ai.bench", description=__doc__.split("\n\n")[0])
    ap.add_argument("--base-url", required=True, help="OpenAI-compatible base URL, e.g. http://ollama:11434/v1")
    ap.add_argument("--model", required=True)
    ap.add_argument("--api-key", default=os.environ.get("ATP_AI_API_KEY", "local"),
                    help="default: $ATP_AI_API_KEY (keeps a cloud key out of the process list), else 'local'")
    ap.add_argument("--cases", type=Path, default=Path("datasets/smoke/failures.jsonl"))
    ap.add_argument("--contract", default="investigation-v2")
    ap.add_argument("--repeat", type=int, default=1, help="run every case this many times")
    ap.add_argument("--out", type=Path, default=Path("results"))
    ap.add_argument("--experiment", default="E03", help="name in the report: E02 cloud model, E03 local model")
    args = ap.parse_args(argv)

    contract = contract_mod.load(args.contract)
    cases = load_cases(args.cases)
    endpoint = Endpoint(args.base_url, args.model, args.api_key)
    outcomes: list[Outcome] = []
    for round_ in range(args.repeat):
        for case in cases:
            o = replay(case, contract, endpoint)
            outcomes.append(o)
            mark = o.category if o.status == "done" else f"ERROR {o.reason}"
            want = case.get("expected", "?")
            print(f"[{round_ + 1}/{args.repeat}] {case['id']:<28} {mark:<24} want {want:<20} {o.seconds:6.1f} s", flush=True)

    summary = summarize(cases, outcomes)
    report = {
        "experiment": args.experiment,
        "datasetLabels": dataset_labels(cases),
        "model": args.model,
        "baseUrl": args.base_url,
        "contract": contract.prompt_version,
        "cases": str(args.cases),
        "repeat": args.repeat,
        "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "python": platform.python_version(),
        "summary": summary,
        "outcomes": [asdict(o) for o in outcomes],
    }
    path = write_report(report, args.out)
    print(json.dumps(summary, indent=2))
    print(f"report: {path}")
    return 0 if summary["done"] else 1


if __name__ == "__main__":
    sys.exit(main())
