"""Só para testes na máquina de quem desenvolve: responde como a API da Anthropic usando o Claude Code já instalado.

    python tests/claude_proxy.py        # mostra as variáveis a exportar e fica no ar até Ctrl-C

Usa sempre o Sonnet 5.6 com esforço low, seja qual for o modelo pedido. Não faz parte do pacote e não serve para
produção: um produto precisa de uma chave da API, porque o acesso de uma pessoa ao Claude Code não pode atender outras.
Aceita só conexões desta máquina com a senha sorteada no início e não lê nem repassa credenciais.
"""

from __future__ import annotations

import json
import os
import secrets
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

MODEL = "claude-sonnet-5-6"
EFFORT = "low"

STEP = """
## Como responder

Você está em uma conversa em que um programa executa as ferramentas para você. Em `steps`, devolva OU as ferramentas a
usar agora (várias, se forem independentes), OU um único passo `answer` com a resposta final. Não invente o resultado
de uma ferramenta: peça e espere.
"""


class Proxy:
    def __init__(self) -> None:
        self.key = secrets.token_urlsafe(24)
        self.cost = 0.0
        self.calls = 0
        # Guardado antes de quem usa o proxy apontar ANTHROPIC_BASE_URL para ele.
        self._env = dict(os.environ)
        self._lock = threading.Lock()
        self._server = ThreadingHTTPServer(("127.0.0.1", 0), self._handler())
        self.url = f"http://127.0.0.1:{self._server.server_port}"

    def __enter__(self) -> Proxy:
        threading.Thread(target=self._server.serve_forever, daemon=True).start()
        return self

    def __exit__(self, *_: object) -> None:
        self._server.shutdown()

    def _handler(self) -> type[BaseHTTPRequestHandler]:
        proxy = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:
                body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
                sent = self.headers.get("x-api-key") or self.headers.get("authorization", "").removeprefix("Bearer ")
                if not secrets.compare_digest(sent, proxy.key):
                    return self.reply(401, error("authentication_error", "senha errada"))
                if self.path.split("?")[0] != "/v1/messages":
                    return self.reply(404, error("not_found_error", self.path))
                request = json.loads(body)
                if request.get("stream"):
                    return self.reply(400, error("invalid_request_error", "este proxy não transmite aos poucos"))
                try:
                    self.reply(200, proxy.answer(request))
                except Exception as failure:
                    self.reply(500, error("api_error", str(failure)))

            def reply(self, status: int, value: dict[str, Any]) -> None:
                body = json.dumps(value).encode()
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args: Any) -> None:
                pass

        return Handler

    def answer(self, request: dict[str, Any]) -> dict[str, Any]:
        tools = request.get("tools") or []
        output = (request.get("output_config") or {}).get("format") or {}
        system = (
            text(request.get("system") or "")
            + STEP
            + "".join(f"\n### {t['name']}\n{t.get('description', '')}\n" for t in tools)
        )
        done = self._claude(system, transcript(request["messages"]), steps(tools, output.get("schema")))
        chosen = done["structured_output"]["steps"]
        uses = [s for s in chosen if s["tool"] != "answer"]
        content: list[dict[str, Any]] = [
            {"type": "tool_use", "id": f"toolu_{secrets.token_hex(8)}", "name": s["tool"], "input": s["input"]}
            for s in uses
        ]
        if not uses:
            final = chosen[-1]["input"] if chosen else {"text": ""}
            content = [{"type": "text", "text": json.dumps(final, ensure_ascii=False) if output else final["text"]}]
        usage = done["usage"]
        return {
            "id": f"msg_{secrets.token_hex(8)}",
            "type": "message",
            "role": "assistant",
            "model": MODEL,
            "content": content,
            "stop_reason": "tool_use" if uses else "end_turn",
            "stop_sequence": None,
            "usage": {
                k: usage.get(k) or 0
                for k in ("input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")
            },
        }

    def _claude(self, system: str, prompt: str, schema: dict[str, Any]) -> dict[str, Any]:
        command = ["claude", "-p", "--model", MODEL, "--effort", EFFORT, "--output-format", "json"]
        # Sem ferramentas, configurações, plugins ou histórico: só o modelo.
        command += ["--safe-mode", "--tools", "", "--strict-mcp-config", "--no-session-persistence"]
        command += ["--max-budget-usd", "1", "--system-prompt", system, "--json-schema", json.dumps(schema)]
        with tempfile.TemporaryDirectory(prefix="proxy-") as empty:
            done = subprocess.run(
                command, input=prompt, cwd=empty, env=self._env, capture_output=True, text=True, timeout=300
            )
        try:
            out: dict[str, Any] = json.loads(done.stdout)
        except ValueError:
            raise RuntimeError(f"claude -p: {(done.stderr or done.stdout)[-500:]}") from None
        if out.get("is_error") or not out.get("structured_output"):
            raise RuntimeError(f"claude -p: {out.get('subtype')} {str(out.get('result'))[:500]}")
        with self._lock:
            self.calls += 1
            self.cost += out.get("total_cost_usd") or 0
        return out


def error(kind: str, message: str) -> dict[str, Any]:
    return {"type": "error", "error": {"type": kind, "message": message}}


def text(content: Any) -> str:
    if isinstance(content, str):
        return content
    return "\n".join(block["text"] for block in content if block.get("type") == "text")


def transcript(messages: list[dict[str, Any]]) -> str:
    """A conversa em um texto só: claude -p recebe um pedido por vez."""
    out = []
    names: dict[str, str] = {}
    for message in messages:
        blocks = message["content"]
        if isinstance(blocks, str):
            blocks = [{"type": "text", "text": blocks}]
        for block in blocks:
            if block["type"] == "text" and block["text"]:
                who = "Pedido" if message["role"] == "user" else "Você respondeu"
                out.append(f"# {who}\n\n{block['text']}")
            elif block["type"] == "tool_use":
                names[block["id"]] = block["name"]
                out.append(f"# Você usou {block['name']}\n\n{json.dumps(block['input'], ensure_ascii=False)}")
            elif block["type"] == "tool_result":
                out.append(f"# Resultado de {names[block['tool_use_id']]}\n\n{text(block.get('content') or '')}")
    return "\n\n".join(out)


def steps(tools: list[dict[str, Any]], answer: dict[str, Any] | None) -> dict[str, Any]:
    """O formato de um passo: qualquer uma das ferramentas ou a resposta final."""
    final = dict(answer or {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]})
    shared = final.pop("$defs", {})
    options = [(t["name"], t["input_schema"]) for t in tools] + [("answer", final)]
    return {
        "type": "object",
        "properties": {
            "steps": {
                "type": "array",
                "minItems": 1,
                "items": {
                    "anyOf": [
                        {
                            "type": "object",
                            "properties": {"tool": {"const": name}, "input": schema},
                            "required": ["tool", "input"],
                            "additionalProperties": False,
                        }
                        for name, schema in options
                    ]
                },
            }
        },
        "required": ["steps"],
        "additionalProperties": False,
        "$defs": shared,
    }


if __name__ == "__main__":
    with Proxy() as running:
        print(f"export ANTHROPIC_BASE_URL={running.url} ANTHROPIC_API_KEY={running.key}")
        print("Só para testes. Ctrl-C encerra.", flush=True)
        try:
            threading.Event().wait()
        except KeyboardInterrupt:
            print(f"{running.calls} chamadas, US$ {running.cost:.2f}")
