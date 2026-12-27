"""O que o agente manda para a API da Anthropic, conferido em um servidor local que a imita."""

from __future__ import annotations

import json
import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

import pytest
from langchain_core.messages import HumanMessage
from langchain_core.tools import tool

from conftest import Project, diagnosis, proposal
from releaselab_agent import Settings, diagnose
from releaselab_agent.model import DEFAULT, NoConclusion, ask, chat_model
from releaselab_agent.schemas import Diagnosis


class Api:
    def __init__(self) -> None:
        self.replies: list[dict[str, Any]] = []
        self.requests: list[dict[str, Any]] = []
        self.headers: list[dict[str, str]] = []

    def text(self, value: Any, stop: str = "end_turn") -> None:
        body = value if isinstance(value, str) else json.dumps(value)
        thinking = {"type": "thinking", "thinking": "", "signature": f"assinatura-{len(self.replies)}"}
        self.replies.append({"content": [thinking, {"type": "text", "text": body}], "stop_reason": stop})

    def use(self, name: str, stop: str = "tool_use", **args: Any) -> None:
        block = {"type": "tool_use", "id": f"toolu_{len(self.replies)}", "name": name, "input": args}
        self.replies.append({"content": [block], "stop_reason": stop})


@pytest.fixture
def api(monkeypatch: pytest.MonkeyPatch) -> Iterator[Api]:
    api = Api()

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self) -> None:
            api.requests.append(json.loads(self.rfile.read(int(self.headers["Content-Length"]))))
            api.headers.append({k.lower(): v for k, v in self.headers.items()})
            reply = api.replies[len(api.requests) - 1]
            message = {"id": f"msg_{len(api.requests)}", "type": "message", "role": "assistant", "stop_sequence": None}
            message |= {"model": api.requests[-1]["model"], "usage": {"input_tokens": 10, "output_tokens": 5}} | reply
            body = json.dumps(message).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args: Any) -> None:
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, args=(0.01,), daemon=True).start()
    monkeypatch.setenv("ANTHROPIC_BASE_URL", f"http://127.0.0.1:{server.server_port}")
    monkeypatch.setenv("ANTHROPIC_API_KEY", "chave-de-teste")
    monkeypatch.delenv("RELEASELAB_AGENT_MODEL", raising=False)
    monkeypatch.delenv("RELEASELAB_AGENT_EFFORT", raising=False)
    yield api
    server.shutdown()


@tool
def look(what: str) -> str:
    """Olha alguma coisa."""
    return f"vi {what}"


def go(model: Any = None) -> tuple[Diagnosis, list[Any]]:
    return ask(model or chat_model(), "Você investiga.", [HumanMessage("por quê?")], [look], Diagnosis)


def test_request_shape(api: Api) -> None:
    api.use("look", what="o código")
    api.text(diagnosis())
    answer, messages = go()
    assert answer.pattern == "request" and len(messages) == 4
    first, second = api.requests
    assert first["model"] == DEFAULT.removeprefix("anthropic:")
    assert first["output_config"]["effort"] == "medium" and first["max_tokens"] == 16_000
    assert first["output_config"]["format"]["type"] == "json_schema"
    assert "server-side-fallback-2026-07-01" in api.headers[0]["anthropic-beta"] and first["fallbacks"] == "default"
    # O que os modelos atuais recusam: amostragem, escolha forçada de ferramenta e raciocínio desligado.
    assert not {"temperature", "top_p", "top_k", "tool_choice"} & first.keys()
    assert first.get("thinking", {}).get("type", "adaptive") == "adaptive"
    assert "cache_control" in json.dumps(first)
    # A conversa só cresce, sem mexer no que já foi enviado. O marcador do cache anda, e isso é esperado.
    assert plain(second)[: len(plain(first))] == plain(first) and second["tools"] == first["tools"]


def plain(request: dict[str, Any]) -> list[Any]:
    out = json.loads(json.dumps(request["messages"]))
    for message in out:
        if isinstance(message["content"], str):
            message["content"] = [{"type": "text", "text": message["content"]}]
        for block in message["content"]:
            block.pop("cache_control", None)
    return out


def test_schema_is_flat(api: Api) -> None:
    """O formato que a API garante: sem dicionários livres, que voltariam vazios sem erro."""
    api.text(diagnosis())
    go()

    def objects(node: Any) -> Iterator[dict[str, Any]]:
        if isinstance(node, dict):
            if node.get("type") == "object":
                yield node
            for value in node.values():
                yield from objects(value)
        elif isinstance(node, list):
            for value in node:
                yield from objects(value)

    found = list(objects(api.requests[0]["output_config"]["format"]["schema"]))
    assert len(found) == 2
    assert all(o["additionalProperties"] is False and set(o["required"]) == set(o["properties"]) for o in found)


def test_other_models(api: Api) -> None:
    api.text(diagnosis())
    go(chat_model("anthropic:claude-haiku-5-5", "low"))
    assert "fallbacks" not in api.requests[0] and api.requests[0]["output_config"]["effort"] == "low"


@pytest.mark.parametrize("stop", ["schema_enforcement_failed", "max_tokens"])
def test_an_incomplete_answer_is_asked_again(api: Api, stop: str) -> None:
    api.use("look", stop=stop, what="pela metade")  # a ferramenta de uma resposta incompleta não pode rodar
    api.text(diagnosis())
    answer, messages = go()
    assert answer.confidence == "alta" and len(messages) == 2
    assert api.requests[0]["messages"] == api.requests[1]["messages"]


@pytest.mark.parametrize("body", ['{"pattern": "request"', "não sei"])
def test_gives_up_without_a_valid_answer(api: Api, body: str) -> None:
    api.text(body, stop="max_tokens")
    api.text(body, stop="max_tokens")
    with pytest.raises(NoConclusion):
        go()
    assert len(api.requests) == 2


def test_refusal(api: Api) -> None:
    api.replies.append({"content": [], "stop_reason": "refusal"})
    with pytest.raises(NoConclusion, match="recusou"):
        go()


def test_stops_asking_for_more(api: Api) -> None:
    for n in range(26):
        api.use("look", what=str(n))
    api.text(diagnosis())
    _, messages = go()
    results = [m.text for m in messages if m.type == "tool"]
    assert results[23] == "vi 23" and "vi" not in results[24]  # depois do limite, só um aviso


def test_whole_diagnosis(api: Api, project: Project) -> None:
    api.use("search_code", version="B", pattern="quantity")
    api.text(diagnosis())
    api.text(proposal().tool_calls[0]["args"])
    result = diagnose(project.config, settings=Settings(embeddings=None))
    assert "body.quantidade" in result.patch
    assert result.usage == {
        "model": "claude-opus-5-6",
        "calls": 3,
        "input_tokens": 30,
        "output_tokens": 15,
    }
    assert "chave-de-teste" not in json.dumps(api.requests)
