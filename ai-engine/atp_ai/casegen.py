"""Helpers to write failure cases in the shape query.InvestigationEvidence
gives the investigation agent and the rules (failureContext, stableHistory,
triageHistory, similarFailures, rulesTrackRecord)."""

from __future__ import annotations

import json
from pathlib import Path

COMMIT_OLD, COMMIT_NEW = "4b1e0c2", "9d7a3f1"
STATUS = {"p": "passed", "f": "failed", "k": "flaky_pass", "t": "timed_out"}


def history(pattern: str, env: str = "staging", commit_split: int | None = None, envs: str = "") -> list[dict]:
    """Earlier results of the same test, newest first.

    pattern: one letter per run — p passed, f failed, k flaky_pass (passed on
    retry), t timed_out. commit_split: the newest n runs are on the new
    commit, the rest on the old one. envs: one letter per run overriding env
    (s staging, d dev, p prod), for "fails only in one environment"."""
    names = {"s": "staging", "d": "dev", "p": "prod"}
    out = []
    for i, ch in enumerate(pattern):
        commit = COMMIT_NEW if commit_split is not None and i < commit_split else COMMIT_OLD
        out.append({
            "status": STATUS[ch], "durationMs": 4200 + 37 * i, "branch": "main", "commitSha": commit,
            "environment": names[envs[i]] if i < len(envs) else env,
            "startedAt": f"2026-11-{28 - i // 2:02d}T{(i * 5) % 24:02d}:15:00Z",
        })
    return out


def case(cid: str, expected: str, title: str, file: str, message: str, stack: str,
         hist: list[dict], env: str = "staging", attempts: int = 2, decisions: list | None = None,
         similar: list | None = None, note: str = "", attempt_ms: int | None = None) -> dict:
    ms = attempt_ms if attempt_ms is not None else (30500 if "Timeout" in message or "timeout" in message else 2100)
    tries = [{
        "attempt": n, "status": "failed", "durationMs": ms,
        "artifacts": [], "message": message, "stack": stack,
    } for n in range(attempts)]
    evidence = {
        "failureContext": {
            "result": {"displayName": title, "filePath": file, "finalStatus": "failed", "retries": attempts - 1},
            "branch": "main", "commitSha": COMMIT_NEW, "environment": env, "attempts": tries,
        },
        "stableHistory": hist,
        "triageHistory": decisions or [],
    }
    if similar:
        evidence["similarFailures"] = similar
    return {"id": cid, "label": "synthetic", "expected": expected, "note": note, "evidence": evidence}


def write(cases: list[dict], out: Path) -> None:
    ids = [c["id"] for c in cases]
    if len(ids) != len(set(ids)):
        raise ValueError("duplicate case id")
    out.write_text("".join(json.dumps(c, ensure_ascii=False) + "\n" for c in cases), encoding="utf-8", newline="\n")
    print(f"{len(cases)} cases -> {out}")
