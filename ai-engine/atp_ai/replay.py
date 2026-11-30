"""Replay the investigation agent on one case against an OpenAI-compatible
endpoint (Ollama, vLLM, a cloud provider) — the loop of
backend/internal/triage runInvestigation, with the case's stored evidence
answering the tool calls instead of the database.
"""

from __future__ import annotations

import json
import time
import urllib.error
import urllib.request
from dataclasses import dataclass, field
from typing import Any

from .contract import Contract, finish_problem, validate


@dataclass
class Turn:
    seconds: float
    prompt_tokens: int = 0
    completion_tokens: int = 0
    action: str = ""
    tool: str = ""


@dataclass
class Outcome:
    case_id: str
    status: str  # "done" or "error"
    reason: str = ""  # why "error": http, not_json, schema, contract, invented_source, unknown_tool, turn_limit
    category: str = ""
    confidence: float = 0.0
    evidence: list[dict[str, Any]] = field(default_factory=list)
    suggested_action: str = ""
    turns: list[Turn] = field(default_factory=list)
    detail: str = ""

    @property
    def seconds(self) -> float:
        return sum(t.seconds for t in self.turns)


def go_json(value: Any) -> str:
    """json.Marshal's spelling: compact, map keys sorted, <>& escaped."""
    text = json.dumps(value, separators=(",", ":"), sort_keys=True, ensure_ascii=False)
    return text.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")


class Endpoint:
    def __init__(self, base_url: str, model: str, api_key: str = "local", timeout: float = 600):
        self.base_url = base_url.rstrip("/")
        self.model = model
        self.api_key = api_key
        self.timeout = timeout

    def complete(self, contract: Contract, user: str) -> tuple[str, dict[str, Any]]:
        body = {
            "model": self.model,
            "max_tokens": contract.max_tokens,
            "response_format": {
                "type": "json_schema",
                "json_schema": {"name": "answer", "strict": True, "schema": contract.schema},
            },
            "messages": [
                {"role": "system", "content": contract.system},
                {"role": "user", "content": user},
            ],
        }
        req = urllib.request.Request(
            self.base_url + "/chat/completions",
            data=json.dumps(body).encode(),
            headers={"Content-Type": "application/json", "Authorization": f"Bearer {self.api_key}"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            answer = json.load(resp)
        content = answer["choices"][0]["message"].get("content") or ""
        return content, answer.get("usage") or {}


def tool_answer(evidence: dict[str, Any], key: str, contract: Contract) -> Any:
    """What a tool returns: an evidence key, or one the server composes from
    several (composeEvidence in backend/internal/triage)."""
    if key in contract.composite:
        return {field: evidence.get(src) or [] for field, src in contract.composite[key].items()}
    return evidence.get(key) or []


def replay(case: dict[str, Any], contract: Contract, endpoint: Endpoint) -> Outcome:
    evidence = case["evidence"]
    observed: dict[str, Any] = {contract.first_tool: evidence.get(contract.first_tool_key)}
    out = Outcome(case_id=case["id"], status="error")
    tool_count = 1
    for _ in range(contract.max_turns):
        user = go_json({"instruction": contract.instruction, "observations": observed})
        started = time.perf_counter()
        try:
            content, usage = endpoint.complete(contract, user)
        except (urllib.error.URLError, TimeoutError, KeyError, ValueError) as err:
            out.turns.append(Turn(seconds=time.perf_counter() - started))
            out.reason, out.detail = "http", str(err)
            return out
        turn = Turn(
            seconds=time.perf_counter() - started,
            prompt_tokens=int(usage.get("prompt_tokens") or 0),
            completion_tokens=int(usage.get("completion_tokens") or 0),
        )
        out.turns.append(turn)
        try:
            answer = json.loads(content)
        except json.JSONDecodeError:
            out.reason, out.detail = "not_json", content[:300]
            return out
        problems = validate(answer, contract.schema)
        if problems:
            out.reason, out.detail = "schema", "; ".join(problems[:5])
            return out
        turn.action, turn.tool = answer["action"], answer["tool"]
        if answer["action"] == "finish":
            problem = finish_problem(answer, observed, contract.categories)
            if problem:
                out.reason, out.detail = problem, json.dumps(answer["evidence"])[:300]
                return out
            out.status = "done"
            out.category = answer["category"]
            out.confidence = float(answer["confidence"])
            out.evidence = answer["evidence"]
            out.suggested_action = answer["suggestedAction"]
            return out
        key = contract.tools.get(answer["tool"], "")
        if not key or tool_count >= contract.max_tools:
            out.reason, out.detail = "unknown_tool", answer["tool"]
            return out
        observed[answer["tool"]] = tool_answer(evidence, key, contract)
        tool_count += 1
    out.reason = "turn_limit"
    return out
