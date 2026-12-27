"""Agenda de uma clínica. A sessão de quem abriu a página fica em um cookie assinado."""

import hashlib
import hmac
import json
import os
import secrets
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

VERSAO = os.environ.get("VERSAO", "1.9.0")
CONSULTAS = Path(os.environ.get("RELEASELAB_DATA_DIR", ".")) / "consultas.json"

# Sem SECRET_KEY definida, cada início do servidor sorteia outra chave, e as sessões abertas deixam de valer.
CHAVE = os.environ.get("SECRET_KEY") or secrets.token_hex()

PAGINA = f"""<!DOCTYPE html>
<html lang="pt-BR">
<meta charset="utf-8">
<link rel="icon" href="data:,">
<title>Agenda {VERSAO}</title>
<form>
  <label>Paciente <input name="paciente" required></label>
  <button>Agendar</button>
</form>
<p role="status"></p>
<script>
  document.querySelector('form').addEventListener('submit', async (event) => {{
    event.preventDefault();
    const res = await fetch('/consultas', {{
      method: 'POST',
      headers: {{ 'content-type': 'application/json' }},
      body: JSON.stringify({{ paciente: event.target.paciente.value }}),
    }});
    document.querySelector('[role=status]').textContent = res.ok ? 'Consulta agendada' : 'Sua sessão expirou';
  }});
</script>
</html>"""


def assina(sessao: str) -> str:
    return hmac.new(CHAVE.encode(), sessao.encode(), hashlib.sha256).hexdigest()


def consultas() -> list:
    return json.loads(CONSULTAS.read_text("utf-8")) if CONSULTAS.exists() else []


class Agenda(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        if self.path == "/consultas/total":
            return self.responde(200, {"total": len(consultas())})
        if self.path != "/":
            return self.responde(404, {"error": "não encontrado"})
        sessao = secrets.token_hex(8)
        cookie = f"sessao={sessao}.{assina(sessao)}; HttpOnly; SameSite=Lax; Path=/"
        self.responde(200, PAGINA, {"Set-Cookie": cookie})

    def do_POST(self):
        pedido = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path != "/consultas":
            return self.responde(404, {"error": "não encontrado"})
        if not self.sessao_valida():
            return self.responde(401, {"error": "sessão inválida"})
        CONSULTAS.write_text(json.dumps([*consultas(), pedido]), "utf-8")
        self.responde(201, {"ok": True})

    def sessao_valida(self) -> bool:
        cookie = SimpleCookie(self.headers.get("Cookie", "")).get("sessao")
        sessao, _, assinatura = cookie.value.partition(".") if cookie else ("", "", "")
        return hmac.compare_digest(assinatura, assina(sessao))

    def responde(self, status, corpo, cabecalhos=None):
        texto = corpo if isinstance(corpo, str) else json.dumps(corpo, ensure_ascii=False)
        tipo = "text/html; charset=utf-8" if isinstance(corpo, str) else "application/json"
        self.send_response(status)
        for nome, valor in {"Content-Type": tipo, **(cabecalhos or {})}.items():
            self.send_header(nome, valor)
        self.send_header("Content-Length", str(len(texto.encode())))
        self.end_headers()
        self.wfile.write(texto.encode())


ThreadingHTTPServer(("127.0.0.1", int(os.environ.get("PORT", 8000))), Agenda).serve_forever()
