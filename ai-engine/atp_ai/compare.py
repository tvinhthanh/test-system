"""Put experiment reports side by side as a Markdown table — the form that
goes into backend/GATES.md and the week 12 report.

    python -m atp_ai.compare results/E01-*.json results/E03-*.json
"""

from __future__ import annotations

import argparse
import json
import math
import sys
from pathlib import Path


def fmt(x: float, digits: int = 2) -> str:
    return "—" if x is None or (isinstance(x, float) and math.isnan(x)) else f"{x:.{digits}f}"


def table(reports: list[dict]) -> str:
    rows = [
        "| Thí nghiệm | Model | Dữ liệu | Case | Ra kết luận | Accuracy | Macro-F1 [95 % CI] | ECE | Brier | Giây p50 / p95 |",
        "|---|---|---|---:|---:|---:|---|---:|---:|---|",
    ]
    for r in reports:
        s = r["summary"]
        low, high = s["macroF1CI95"]
        cal = s.get("calibration") or {}
        rows.append(
            f"| {r['experiment']} | `{r['model']}` | {', '.join(r.get('datasetLabels', []))} | {s['cases']} "
            f"| {fmt(s['doneRate'] * 100, 0)} % | {fmt(s['accuracy'])} | {fmt(s['macroF1'])} [{fmt(low)}, {fmt(high)}] "
            f"| {fmt(cal.get('ece', math.nan))} | {fmt(cal.get('brier', math.nan))} "
            f"| {fmt(s['secondsP50'], 1)} / {fmt(s['secondsP95'], 1)} |"
        )
    if any("synthetic" in r.get("datasetLabels", []) for r in reports):
        rows.append("")
        rows.append("Dữ liệu `synthetic`: so sánh các cách trên cùng đầu vào, không phải chất lượng (ADR-002 §3.1).")
    return "\n".join(rows)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="atp_ai.compare", description=__doc__.split("\n\n")[0])
    ap.add_argument("reports", nargs="+", type=Path)
    args = ap.parse_args(argv)
    reports = [json.loads(p.read_text(encoding="utf-8")) for p in args.reports]
    cases = {r["cases"] for r in reports}
    if len(cases) > 1:
        print(f"warning: the reports use different case files: {sorted(cases)}", file=sys.stderr)
    sys.stdout.reconfigure(encoding="utf-8")
    print(table(reports))
    return 0


if __name__ == "__main__":
    sys.exit(main())
