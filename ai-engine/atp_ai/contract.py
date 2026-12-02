"""The investigation agent's contract, read from the file the Go side tests.

backend/internal/triage keeps contracts/<promptVersion>.json identical to
what it sends (TestInvestigationContract), so a replay here asks a model
exactly what the server asks it. The checks below mirror the server's:
llm.Validate for the answer's shape, runInvestigation for its meaning.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Any

CONTRACTS = Path(__file__).resolve().parent.parent / "contracts"


@dataclass(frozen=True)
class Contract:
    prompt_version: str
    system: str
    instruction: str
    schema: dict[str, Any]
    max_tokens: int
    max_turns: int
    max_tools: int
    tools: dict[str, str]
    composite: dict[str, dict[str, str]]
    first_tool: str
    first_tool_key: str

    @property
    def categories(self) -> list[str]:
        return list(self.schema["properties"]["category"]["enum"])


def load(version: str = "investigation-v2", directory: Path = CONTRACTS) -> Contract:
    raw = json.loads((directory / f"{version}.json").read_text(encoding="utf-8"))
    return Contract(
        prompt_version=raw["promptVersion"],
        system=raw["system"],
        instruction=raw["instruction"],
        schema=raw["schema"],
        max_tokens=raw["maxTokens"],
        max_turns=raw["maxTurns"],
        max_tools=raw["maxTools"],
        tools=raw["tools"],
        composite=raw.get("composite", {}),
        first_tool=raw["firstTool"],
        first_tool_key=raw["firstToolKey"],
    )


def validate(value: Any, schema: dict[str, Any], path: str = "$") -> list[str]:
    """Problems with value against the subset of JSON schema the server checks
    (type, enum, required, additionalProperties, items, bounds). Empty = valid."""
    problems: list[str] = []
    kind = schema.get("type")
    checks = {
        "object": lambda v: isinstance(v, dict),
        "array": lambda v: isinstance(v, list),
        "string": lambda v: isinstance(v, str),
        "number": lambda v: isinstance(v, (int, float)) and not isinstance(v, bool),
        "integer": lambda v: isinstance(v, int) and not isinstance(v, bool),
        "boolean": lambda v: isinstance(v, bool),
    }
    if kind in checks and not checks[kind](value):
        return [f"{path}: want {kind}"]
    if "enum" in schema and value not in schema["enum"]:
        problems.append(f"{path}: {value!r} is not one of {schema['enum']}")
    if kind == "object":
        props = schema.get("properties", {})
        for name in schema.get("required", []):
            if name not in value:
                problems.append(f"{path}.{name}: required")
        for name, item in value.items():
            if name in props:
                problems += validate(item, props[name], f"{path}.{name}")
            elif schema.get("additionalProperties") is False:
                problems.append(f"{path}.{name}: not allowed")
    if kind == "array":
        if "maxItems" in schema and len(value) > schema["maxItems"]:
            problems.append(f"{path}: over {schema['maxItems']} items")
        for i, item in enumerate(value):
            problems += validate(item, schema.get("items", {}), f"{path}[{i}]")
    if kind == "string" and "maxLength" in schema and len(value) > schema["maxLength"]:
        problems.append(f"{path}: over {schema['maxLength']} characters")
    if kind in ("number", "integer"):
        if "minimum" in schema and value < schema["minimum"]:
            problems.append(f"{path}: below {schema['minimum']}")
        if "maximum" in schema and value > schema["maximum"]:
            problems.append(f"{path}: above {schema['maximum']}")
    return problems


def finish_problem(answer: dict[str, Any], observed: dict[str, Any], categories: list[str]) -> str | None:
    """Why the server would refuse this finished hypothesis, or None."""
    evidence = answer.get("evidence") or []
    confidence = answer.get("confidence")
    if (
        answer.get("category") not in categories
        or not isinstance(confidence, (int, float))
        or not 0 <= confidence <= 1
        or not 1 <= len(evidence) <= 10
    ):
        return "contract"
    for fact in evidence:
        if fact.get("source") not in observed or not str(fact.get("fact", "")).strip():
            return "invented_source"
    return None
