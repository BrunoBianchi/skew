from __future__ import annotations

import json
from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Thread

import pytest

from releaselab import Client, ReleaseLabError


class Server(HTTPServer):
    """Responde com o que o teste preparou e guarda os pedidos."""

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.requests = []
        self.answers = {}
        self.url = f"http://127.0.0.1:{self.server_port}"


class Handler(BaseHTTPRequestHandler):
    def answer(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        self.server.requests.append((self.command, self.path, self.headers.get("Authorization"), body.decode()))
        answers = self.server.answers.get(self.path.split("?")[0], [(404, {"error": "não encontrado"})])
        status, content = answers.pop(0) if len(answers) > 1 else answers[0]
        self.send_response(status)
        if status == 302:
            self.send_header("Location", "/outro")
        self.end_headers()
        self.wfile.write(content if isinstance(content, bytes) else json.dumps(content).encode())

    do_GET = do_POST = do_DELETE = answer

    def log_message(self, *args):
        pass


@pytest.fixture
def server():
    with Server() as s:
        Thread(target=s.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True).start()
        yield s
        s.shutdown()


@pytest.fixture
def client(server):
    return Client(server.url + "/", "segredo")


def test_address(monkeypatch):
    monkeypatch.delenv("RELEASELAB_SERVER_URL", raising=False)
    monkeypatch.delenv("RELEASELAB_SERVER_TOKEN", raising=False)
    for url, token in [(None, "t"), ("lab.exemplo", "t"), ("https://lab.exemplo", None), ("http://lab.exemplo", "t")]:
        with pytest.raises(ReleaseLabError):
            Client(url, token)
    Client("http://lab.exemplo", "t", allow_http=True)
    monkeypatch.setenv("RELEASELAB_SERVER_URL", "https://lab.exemplo")
    monkeypatch.setenv("RELEASELAB_SERVER_TOKEN", "t")
    Client()


def test_requests(server, client):
    server.answers = {
        "/v1/releases": [(200, [])],
        "/v1/runs": [(202, {"id": "1"})],
        "/v1/releases/a%2Fb": [(204, b"")],
        "/v1/releases/1/evidence/x/a%20b.log": [(200, b"\x00log")],
    }
    assert client.releases(project="loja & cia", pull=7) == []
    assert client.start_run("loja", b="main") == {"id": "1"}
    client.delete_release("a/b")
    assert client.evidence("1", "evidence/x/a b.log") == b"\x00log"
    assert [r[:2] for r in server.requests] == [
        ("GET", "/v1/releases?project=loja+%26+cia&pull=7"),
        ("POST", "/v1/runs"),
        ("DELETE", "/v1/releases/a%2Fb"),
        ("GET", "/v1/releases/1/evidence/x/a%20b.log"),
    ]
    assert {r[2] for r in server.requests} == {"Bearer segredo"}
    assert json.loads(server.requests[1][3]) == {"project": "loja", "b": "main"}


def test_gate(server, client):
    path = "/v1/projects/loja/gates/sha256%3Aabc"
    server.answers = {path: [(200, {"approved": True}), (409, {"approved": False, "reason": "reprovada"})]}
    assert client.gate("loja", "sha256:abc")["approved"]
    assert client.gate("loja", "sha256:abc", baseline="v1")["reason"] == "reprovada"
    with pytest.raises(ReleaseLabError, match="HTTP 404: não encontrado") as error:
        client.gate("loja", "nunca testada")
    assert error.value.status == 404


def test_redirect_is_not_followed(server, client):
    server.answers = {"/v1/overview": [(302, b"")], "/outro": [(200, {})]}
    with pytest.raises(ReleaseLabError):
        client.overview()
    assert len(server.requests) == 1


def test_wait(server, client):
    server.answers = {"/v1/runs/1": [(200, {"status": "queued"}), (200, {"status": "running"}), (200, {"status": "done"})]}
    assert client.wait("1", interval=0.01)["status"] == "done"
    server.answers = {"/v1/runs/1": [(200, {"status": "running"})]}
    with pytest.raises(ReleaseLabError, match="não terminou"):
        client.wait("1", timeout=0.02, interval=0.01)


def test_server_down():
    with pytest.raises(ReleaseLabError, match="não foi possível falar"):
        Client("http://127.0.0.1:9", "t").overview()
