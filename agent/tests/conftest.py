"""Um projeto pequeno com uma incompatibilidade de verdade, um relatório como o do motor e um modelo com respostas
prontas. Nada aqui usa rede."""

from __future__ import annotations

import json
import subprocess
from pathlib import Path
from typing import Any

import pytest
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AIMessage
from langchain_core.outputs import ChatGeneration, ChatResult
from pydantic import PrivateAttr

from releaselab_agent import Settings

CONFIG = """\
project: loja
app:
  start: node server.js
  env: { MODO: teste }
versions:
  A: { git: auto }
  B: { git: HEAD }
scenarios:
  - { id: pedido, test: tests/pedido.spec.ts }
"""
SERVER = """\
import http from 'node:http';

const page = `<form><input name="{field}"></form>
<script>send({{ {field}: 10 }})</script>`;

function create(body) {{
  if (!Number.isInteger(body.{field})) {{
    return [400, {{ error: 'campo {field} ausente' }}];
  }}
  return [201, {{ total: body.{field} }}];
}}

http.createServer().listen(process.env.PORT);
"""


def git(root: Path, *args: str) -> str:
    who = ("-c", "user.name=teste", "-c", "user.email=teste@localhost", "-c", "commit.gpgsign=false")
    return subprocess.run(["git", "-C", root, *who, *args], check=True, capture_output=True, text=True).stdout.strip()


def commit(root: Path, message: str, files: dict[str, str]) -> str:
    for path, text in files.items():
        (root / path).parent.mkdir(parents=True, exist_ok=True)
        (root / path).write_text(text, "utf-8")
    git(root, "add", "--all")
    git(root, "commit", "--quiet", "-m", message)
    return git(root, "rev-parse", "HEAD")


def request(version: str, method: str, path: str, status: int, **more: Any) -> dict[str, Any]:
    event = {"offsetMs": 900, "kind": "request", "version": version, "method": method, "path": path, "status": status}
    return event | {"resource": "fetch"} | more


def run(status: str, *after: dict[str, Any], error: str = "") -> dict[str, Any]:
    timeline = [
        {"offsetMs": 0, "kind": "begin", "message": "teste iniciado"},
        {"offsetMs": 500, "kind": "switch", "message": "deploy simulado"},
        *({**event, "afterSwitch": True} for event in after),
    ]
    return {"index": 1, "status": status, "durationMs": 10, "timeline": timeline, "evidence": [], "error": error}


def report(a: str, b: str, verdict: str = "TRANSITION_REGRESSION", source: str = "git") -> dict[str, Any]:
    sent, sent_b = '{"quantidade":10}', '{"quantity":10}'
    refused = request(
        "B",
        "POST",
        "/api/orders",
        400,
        requestBody=sent,
        responseBody='{"error":"campo quantity ausente"}',
        anomaly="B respondeu 400 a POST /api/orders",
    )
    cells = {
        "A-A": run("PASS", request("A", "POST", "/api/orders", 201, requestBody=sent)),
        "B-B": run("PASS", request("B", "POST", "/api/orders", 201, requestBody=sent_b)),
        "A-B": run("FAIL", refused, error='Expected: "Pedido salvo"\nReceived: "Não foi possível salvar"'),
    }
    if verdict == "FAIL":
        cells["B-B"] = run("FAIL", refused, error="B não salva nem sozinha")
    return {
        "schemaVersion": 1,
        "tool": "teste",
        "project": "loja",
        "startedAt": "2026-01-02T03:04:05Z",
        "durationMs": 1,
        "verdict": verdict,
        "approved": False,
        "versions": {
            "A": {"label": "1.0.0", "source": source, "ref": "v1.0.0", "id": a},
            "B": {"label": "2.0.0", "source": source, "ref": "HEAD", "id": b},
        },
        "scenarios": [
            {
                "id": "pedido",
                "test": "tests/pedido.spec.ts",
                "critical": True,
                "verdict": verdict,
                "reason": "A-A e B-B passam, A-B falha.",
                "reproduce": "releaselab reproduce",
                "divergence": {"run": 1, "event": refused},
                "cells": [{"transition": t, "status": r["status"], "runs": [r]} for t, r in cells.items()],
            }
        ],
    }


class Project:
    def __init__(self, root: Path) -> None:
        self.root = root
        git(root.parent, "init", "--quiet", "--initial-branch=main", str(root))
        base = {
            "releaselab.yml": CONFIG,
            "tests/pedido.spec.ts": "test('pedido', async () => {});\n",
            ".gitignore": "node_modules/\n.env\n.releaselab/\n",
            "README.md": "# Loja\n",
        }
        self.a = commit(root, "1.0.0", {**base, "server.js": SERVER.format(field="quantidade")})
        self.b = commit(root, "2.0.0", {"server.js": SERVER.format(field="quantity")})
        self.config = str(root / "releaselab.yml")
        self.write(report(self.a, self.b))

    def write(self, data: dict[str, Any]) -> None:
        folder = self.root / ".releaselab" / "report"
        folder.mkdir(parents=True, exist_ok=True)
        (folder / "report.json").write_text(json.dumps(data), "utf-8")


@pytest.fixture
def project(tmp_path: Path) -> Project:
    root = tmp_path / "loja"
    return Project(root)


class Scripted(BaseChatModel):
    """Devolve as respostas na ordem e guarda o que recebeu."""

    replies: list[AIMessage]
    _seen: list[list[Any]] = PrivateAttr(default_factory=list)
    _tools: list[Any] = PrivateAttr(default_factory=list)

    @property
    def _llm_type(self) -> str:
        return "scripted"

    @property
    def seen(self) -> list[list[Any]]:
        return self._seen

    def bind_tools(self, tools: Any, **kwargs: Any) -> Any:
        self._tools = list(tools)
        return self

    def _generate(self, messages: Any, stop: Any = None, run_manager: Any = None, **kwargs: Any) -> ChatResult:
        self._seen.append(list(messages))
        reply = self.replies[len(self._seen) - 1]
        return ChatResult(generations=[ChatGeneration(message=reply.model_copy(update={"id": f"m{len(self._seen)}"}))])


def call(name: str, **args: Any) -> AIMessage:
    return AIMessage("", tool_calls=[{"name": name, "args": args, "id": f"{name}-{len(args)}", "type": "tool_call"}])


def diagnosis(**changes: Any) -> dict[str, Any]:
    return {
        "pattern": "request",
        "summary": "B exige quantity, e a página de A envia quantidade.",
        "explanation": "A página aberta manda quantidade. B só lê quantity e responde 400.",
        "confidence": "alta",
        "citations": [
            {"version": "A", "path": "server.js", "quote": "<script>send({ quantidade: 10 })</script>"},
            {"version": "B", "path": "server.js", "quote": "if (!Number.isInteger(body.quantity)) {"},
        ],
        "fix": "Aceitar os dois nomes em create.",
        "rollout": "Remover quando ninguém mais tiver a versão 1.0.0 aberta.",
        "unknowns": "",
    } | changes


FIX = {
    "path": "server.js",
    "old": "function create(body) {\n",
    "new": "function create(body) {\n  body.quantity ??= body.quantidade; // páginas da 1.0.0; remover na 2.2\n",
}


def answer(**changes: Any) -> AIMessage:
    return call("Diagnosis", **diagnosis(**changes))


def proposal(*edits: dict[str, str], note: str = "Remover na 2.2.") -> AIMessage:
    return call("Proposal", edits=list(edits or (FIX,)), note=note)


def settings(*replies: AIMessage, binary: str = "releaselab") -> Settings:
    return Settings(model=Scripted(replies=list(replies)), embeddings=None, binary=binary)
