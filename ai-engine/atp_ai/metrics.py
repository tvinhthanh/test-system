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
