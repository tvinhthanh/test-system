"""Retrieval evaluation (QĐ-20 week 6, ADR-002 §3.3): given one failure,
does a method rank the failures of the same cause first?

    cd backend && go run ./cmd/evalrules -docs ../ai-engine/datasets/retrieval-v0/failures.jsonl \\
        > ../ai-engine/results/docs.jsonl
    cd ../ai-engine && python -m atp_ai.retrieval --cases datasets/retrieval-v0/failures.jsonl \\
        --docs results/docs.jsonl [--base-url http://ollama:11434/v1 --model bge-m3]

Methods: text (BM25 over the documents), vector (cosine of embeddings from
--base-url, when given) and hybrid (reciprocal rank fusion of both, k = 60,
each list cut at 20 — what triage.HybridFailures does).

The text half here is BM25 in Python, an approximation of the server's
Postgres full text (ts_rank_cd over an OR of the document's words); the
tokenizer mimics the 'simple' parser. Numbers for exactly what runs in
production come from the database, not from this file.
"""

from __future__ import annotations

import argparse
import json
import math
import re
import sys
import time
import urllib.request
from collections import Counter
from pathlib import Path
from typing import Any

from .bench import load_cases
from .metrics import percentile

RRF_K = 60
LIST_CUT = 20
TOKEN = re.compile(r"[a-z0-9_]+(?:[.-][a-z0-9_]+)*")


def tokens(text: str) -> list[str]:
    """Close to to_tsvector('simple', …): lower case, words and dotted or
    hyphenated words kept whole and also split into their parts."""
    out = []
    for t in TOKEN.findall(text.lower()):
        out.append(t)
        parts = re.split(r"[.-]", t)
        if len(parts) > 1:
            out.extend(p for p in parts if p)
    return [t for t in out if len(t) >= 2]


class BM25:
    def __init__(self, docs: dict[str, str], k1: float = 1.2, b: float = 0.75):
        self.ids = list(docs)
        self.tf = {i: Counter(tokens(docs[i])) for i in self.ids}
        self.len = {i: sum(self.tf[i].values()) for i in self.ids}
        self.avg = sum(self.len.values()) / max(1, len(self.ids))
        df = Counter(t for i in self.ids for t in self.tf[i])
        n = len(self.ids)
        self.idf = {t: math.log(1 + (n - d + 0.5) / (d + 0.5)) for t, d in df.items()}
        self.k1, self.b = k1, b

    def rank(self, query_id: str) -> list[str]:
        q = set(self.tf[query_id])
        scores = {}
        for i in self.ids:
            if i == query_id:
                continue
            s = 0.0
            for t in q & set(self.tf[i]):
                f = self.tf[i][t]
                s += self.idf[t] * f * (self.k1 + 1) / (f + self.k1 * (1 - self.b + self.b * self.len[i] / self.avg))
            if s > 0:
                scores[i] = s
        return sorted(scores, key=lambda i: (-scores[i], i))


def embed_all(base_url: str, model: str, api_key: str, texts: dict[str, str], batch: int = 32) -> dict[str, list[float]]:
    ids = list(texts)
    out: dict[str, list[float]] = {}
    for start in range(0, len(ids), batch):
        chunk = ids[start:start + batch]
        req = urllib.request.Request(
            base_url.rstrip("/") + "/embeddings",
            data=json.dumps({"model": model, "input": [texts[i] for i in chunk]}).encode(),
            headers={"Content-Type": "application/json", "Authorization": f"Bearer {api_key}"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=600) as resp:
            data = json.load(resp)["data"]
        for d in data:
            out[chunk[d["index"]]] = d["embedding"]
    return out


def cosine_rank(vecs: dict[str, list[float]], query_id: str) -> list[str]:
    def norm(v):
        return math.sqrt(sum(x * x for x in v)) or 1.0
    q = vecs[query_id]
    nq = norm(q)
    sims = {i: sum(a * b for a, b in zip(q, v)) / (nq * norm(v)) for i, v in vecs.items() if i != query_id}
    return sorted(sims, key=lambda i: (-sims[i], i))


def error_key(doc: str) -> str:
    """The server's errorKey (query.similarFailures) as far as the document
    shows it: the first error line, lower case, numbers already folded."""
    for line in doc.splitlines():
        if line.startswith("error: "):
            return re.sub(r"\s+", " ", line[len("error: "):].lower()).strip()[:200]
    return ""


def exact_rank(docs: dict[str, str], query_id: str) -> list[str]:
    key = error_key(docs[query_id])
    return sorted(i for i in docs if i != query_id and key and error_key(docs[i]) == key)


def rerank_list(rerank_url: str, query: str, candidates: list[str], docs: dict[str, str]) -> list[str]:
    """Order candidates by a TEI /rerank cross-encoder (what triage does with
    RERANK_URL); candidates it is not given keep their place after."""
    if not candidates:
        return []
    req = urllib.request.Request(
        rerank_url.rstrip("/") + "/rerank",
        data=json.dumps({"query": query, "texts": [docs[c] for c in candidates], "raw_scores": False, "truncate": True}).encode(),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=600) as resp:
        scores = {candidates[s["index"]]: s["score"] for s in json.load(resp)}
    return sorted(candidates, key=lambda c: (-scores.get(c, -1.0), c))


def rrf(*lists: list[str], k: int = RRF_K, cut: int = LIST_CUT) -> list[str]:
    score: dict[str, float] = {}
    for lst in lists:
        for r, i in enumerate(lst[:cut], 1):
            score[i] = score.get(i, 0.0) + 1.0 / (k + r)
    return sorted(score, key=lambda i: (-score[i], i))


def evaluate(ranked: dict[str, list[str]], cause: dict[str, str], k: int = 5) -> dict[str, float]:
    """Recall@k (share of the same-cause failures in the first k, out of at
    most k), MRR (1 / rank of the first same-cause failure) and P@1."""
    recalls, rrs, p1 = [], [], []
    for q, lst in ranked.items():
        rel = {i for i, c in cause.items() if c == cause[q] and i != q}
        if not rel:
            continue
        recalls.append(len(rel & set(lst[:k])) / min(k, len(rel)))
        first = next((r for r, i in enumerate(lst, 1) if i in rel), None)
        rrs.append(1.0 / first if first else 0.0)
        p1.append(1.0 if lst and lst[0] in rel else 0.0)
    n = len(recalls)
    return {
        "queries": n,
        f"recall@{k}": sum(recalls) / n if n else math.nan,
        "mrr": sum(rrs) / n if n else math.nan,
        "p@1": sum(p1) / n if n else math.nan,
        "mrrP10": percentile(rrs, 10),
    }


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="atp_ai.retrieval", description=__doc__.split("\n\n")[0])
    ap.add_argument("--cases", type=Path, default=Path("datasets/retrieval-v0/failures.jsonl"))
    ap.add_argument("--docs", type=Path, required=True, help="output of go run ./cmd/evalrules -docs")
    ap.add_argument("--base-url", help="OpenAI-compatible /v1 for the vector half; text only without it")
    ap.add_argument("--model", default="bge-m3")
    ap.add_argument("--api-key", default="local")
    ap.add_argument("--rerank-url", help="TEI root (http://tei:80) to rerank the hybrid top 20; needs --base-url")
    ap.add_argument("--out", type=Path, default=Path("results"))
    args = ap.parse_args(argv)

    cases = load_cases(args.cases)
    cause = {c["id"]: c["cause"] for c in cases}
    docs = {}
    for line in args.docs.read_text(encoding="utf-8").splitlines():
        if line.strip():
            d = json.loads(line)
            if d.get("text"):
                docs[d["id"]] = d["text"]
    missing = set(cause) - set(docs)
    if missing:
        print(f"no document for {sorted(missing)}", file=sys.stderr)
        return 1

    bm25 = BM25(docs)
    text = {q: bm25.rank(q) for q in docs}
    # exact: what production does today without embeddings (identical error).
    results = {"exact": evaluate({q: exact_rank(docs, q) for q in docs}, cause), "text": evaluate(text, cause)}
    if args.base_url:
        started = time.perf_counter()
        vecs = embed_all(args.base_url, args.model, args.api_key, docs)
        took = time.perf_counter() - started
        vector = {q: cosine_rank(vecs, q) for q in docs}
        results["vector"] = evaluate(vector, cause)
        hybrid = {q: rrf(vector[q], text[q]) for q in docs}
        results["hybrid"] = evaluate(hybrid, cause)
        results["vector"]["embedSecondsPerDoc"] = took / len(docs)
        if args.rerank_url:
            started = time.perf_counter()
            reranked = {q: rerank_list(args.rerank_url, docs[q], hybrid[q][:LIST_CUT], docs) for q in docs}
            results["hybrid+rerank"] = evaluate(reranked, cause)
            results["hybrid+rerank"]["rerankSecondsPerQuery"] = (time.perf_counter() - started) / len(docs)

    report = {
        "experiment": "retrieval",
        "model": args.model if args.base_url else "(text only)",
        "datasetLabels": sorted({c.get("label", "unlabelled") for c in cases}),
        "cases": str(args.cases),
        "causes": len(set(cause.values())),
        "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "results": results,
    }
    args.out.mkdir(parents=True, exist_ok=True)
    path = args.out / f"retrieval-{report['model'].replace(':', '_').replace('/', '_').replace(' ', '').strip('()')}-{report['at'].replace(':', '')}.json"
    path.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8", newline="\n")
    sys.stdout.reconfigure(encoding="utf-8")
    print("| Cách | Truy vấn | Recall@5 | MRR | P@1 |")
    print("|---|---:|---:|---:|---:|")
    for name, r in results.items():
        print(f"| {name} | {r['queries']} | {r['recall@5']:.2f} | {r['mrr']:.2f} | {r['p@1']:.2f} |")
    print(f"report: {path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
