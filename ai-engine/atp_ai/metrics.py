"""Scores for a set of outcomes. Stdlib only, so the harness runs anywhere a
Python 3.11 does — including a throwaway container on the server's ainet."""

from __future__ import annotations

import math
import random
from collections.abc import Sequence


def percentile(values: Sequence[float], p: float) -> float:
    """Nearest-rank percentile (p in 0..100); NaN for no values."""
    if not values:
        return math.nan
    ordered = sorted(values)
    rank = max(1, math.ceil(p / 100 * len(ordered)))
    return ordered[rank - 1]


def accuracy(gold: Sequence[str], predicted: Sequence[str]) -> float:
    if not gold:
        return math.nan
    return sum(g == p for g, p in zip(gold, predicted, strict=True)) / len(gold)


def macro_f1(gold: Sequence[str], predicted: Sequence[str]) -> float:
    """Mean F1 over the categories that appear in gold (an error outcome is a
    wrong prediction, spelled "" by the caller)."""
    labels = sorted(set(gold))
    if not labels:
        return math.nan
    scores = []
    for label in labels:
        tp = sum(g == label and p == label for g, p in zip(gold, predicted, strict=True))
        fp = sum(g != label and p == label for g, p in zip(gold, predicted, strict=True))
        fn = sum(g == label and p != label for g, p in zip(gold, predicted, strict=True))
        denom = 2 * tp + fp + fn
        scores.append(2 * tp / denom if denom else 0.0)
    return sum(scores) / len(scores)


def bootstrap_ci(
    gold: Sequence[str],
    predicted: Sequence[str],
    metric=macro_f1,
    rounds: int = 1000,
    seed: int = 20261130,
) -> tuple[float, float]:
    """95 % percentile bootstrap interval of metric over cases (ADR-002 §3.3)."""
    if not gold:
        return (math.nan, math.nan)
    rng = random.Random(seed)
    n = len(gold)
    samples = []
    for _ in range(rounds):
        idx = [rng.randrange(n) for _ in range(n)]
        samples.append(metric([gold[i] for i in idx], [predicted[i] for i in idx]))
    samples.sort()
    return samples[int(0.025 * rounds)], samples[int(0.975 * rounds) - 1]


def calibration(confidences: Sequence[float], correct: Sequence[bool], bins: int = 5) -> dict:
    """How far stated confidence is from how often the answer was right
    (ADR-002 §3.3): expected calibration error over equal-width bins,
    Brier score, and the bins themselves for a reliability diagram.

    ECE = Σ (n_bin / n) · |accuracy_bin − mean confidence_bin|; 0 is
    perfect. Brier = mean (confidence − correct)²; lower is better, 0.25 is
    what always saying 0.5 scores."""
    pairs = [(min(max(float(c), 0.0), 1.0), bool(k)) for c, k in zip(confidences, correct, strict=True)]
    n = len(pairs)
    if n == 0:
        return {"n": 0, "ece": math.nan, "brier": math.nan, "meanConfidence": math.nan, "accuracy": math.nan, "bins": []}
    table = []
    ece = 0.0
    for b in range(bins):
        lo, hi = b / bins, (b + 1) / bins
        inside = [(c, k) for c, k in pairs if (lo <= c < hi) or (b == bins - 1 and c == 1.0)]
        if not inside:
            table.append({"from": lo, "to": hi, "n": 0, "meanConfidence": None, "accuracy": None})
            continue
        conf = sum(c for c, _ in inside) / len(inside)
        acc = sum(k for _, k in inside) / len(inside)
        ece += len(inside) / n * abs(acc - conf)
        table.append({"from": lo, "to": hi, "n": len(inside), "meanConfidence": round(conf, 3), "accuracy": round(acc, 3)})
    return {
        "n": n,
        "ece": ece,
        "brier": sum((c - k) ** 2 for c, k in pairs) / n,
        "meanConfidence": sum(c for c, _ in pairs) / n,
        "accuracy": sum(k for _, k in pairs) / n,
        "bins": table,
    }
