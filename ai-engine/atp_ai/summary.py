"""One Markdown page from a measurement run on the server (./server/atp.sh
ai measure): the machine, generation speed, the agent replay and the
retrieval comparison — the file to send back and to copy into
backend/GATES.md.

    python -m atp_ai.summary --results results --out results/measure-<time>.md \\
        [--status results/status.txt] [--try results/try.txt]
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import time
from pathlib import Path

from .compare import fmt, table


def newest(results: Path, pattern: str) -> dict | None:
    files = sorted(results.glob(pattern), key=lambda p: p.stat().st_mtime)
    return json.loads(files[-1].read_text(encoding="utf-8")) if files else None


def speed_lines(text: str) -> list[str]:
    """The timing lines `ollama run --verbose` prints."""
    keep = ("total duration", "load duration", "prompt eval rate", "eval rate", "eval count")
    return [line.strip() for line in text.splitlines() if line.strip().lower().startswith(keep)]


def build(results: Path, status: str = "", try_text: str = "") -> str:
    out = [f"# Đo AI trên máy chủ — {time.strftime('%Y-%m-%d %H:%M UTC', time.gmtime())}", ""]
    if status.strip():
        out += ["## Máy và model", "", "```", status.strip()[:4000], "```", ""]
    speed = speed_lines(try_text)
    if speed:
        out += ["## Tốc độ sinh (`ai try`)", "", "```", *speed, "```", ""]
    bench = newest(results, "E03-*.json")
    if bench:
        s = bench["summary"]
        out += ["## Agent với model local (E03)", "", table([bench]), ""]
        if s.get("errors"):
            out += [f"Lỗi theo loại: `{json.dumps(s['errors'])}`", ""]
        out += [
            f"Token sinh/giây (gồm xử lý prompt): {fmt(s.get('completionTokensPerSecond', 0), 1)} · "
            f"prompt lớn nhất: {s.get('promptTokensMax', 0)} token · "
            f"lượt trung bình: {fmt(s.get('turnsMean', 0), 1)}",
            "",
        ]
    retr = newest(results, "retrieval-*.json")
    if retr:
        out += [f"## Truy xuất (`retrieval-v0`, embedding `{retr['model']}`)", "",
                "| Cách | Truy vấn | Recall@5 | MRR | P@1 | Ghi chú |", "|---|---:|---:|---:|---:|---|"]
        for name, r in retr["results"].items():
            note = []
            if "embedSecondsPerDoc" in r:
                note.append(f"embed {r['embedSecondsPerDoc'] * 1000:.0f} ms/doc")
            if "rerankSecondsPerQuery" in r:
                note.append(f"rerank {r['rerankSecondsPerQuery']:.2f} s/truy vấn")
            out.append(f"| {name} | {r['queries']} | {fmt(r['recall@5'])} | {fmt(r['mrr'])} | {fmt(r['p@1'])} | {', '.join(note)} |")
        out.append("")
    if not (bench or retr):
        out += ["Không thấy báo cáo E03 hay retrieval trong `results/` — xem log phía trên.", ""]
    out += ["Dữ liệu tổng hợp (`synthetic-v0`, `retrieval-v0`): so sánh các cách trên cùng đầu vào, không phải chất lượng (ADR-002 §3.1)."]
    return re.sub(r"\n{3,}", "\n\n", "\n".join(out)) + "\n"


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="atp_ai.summary", description=__doc__.split("\n\n")[0])
    ap.add_argument("--results", type=Path, default=Path("results"))
    ap.add_argument("--status", type=Path)
    ap.add_argument("--try", dest="try_file", type=Path)
    ap.add_argument("--out", type=Path, required=True)
    args = ap.parse_args(argv)
    read = lambda p: p.read_text(encoding="utf-8", errors="replace") if p and p.exists() else ""  # noqa: E731
    text = build(args.results, read(args.status), read(args.try_file))
    args.out.write_text(text, encoding="utf-8", newline="\n")
    sys.stdout.reconfigure(encoding="utf-8")
    print(text)
    print(f"summary: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
