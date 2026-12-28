"""Cliente do servidor do ReleaseLab."""

from __future__ import annotations

import json
import os
import time
import urllib.error
import urllib.request
from typing import TYPE_CHECKING, Any, List, Optional
from urllib.parse import quote, urlencode, urlsplit

from releaselab._errors import ReleaseLabError

if TYPE_CHECKING:
    from releaselab.types import Gate, Overview, Project, Release, ReleaseDetail, Run


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    # Um redirecionamento levaria o token a outro endereço.
    def redirect_request(self, *args: Any, **kwargs: Any) -> None:
        return None


_http = urllib.request.build_opener(_NoRedirect)


class Client:
    """Consulta resultados e pede execuções a um ``releaselab-api``.

    Sem argumentos, usa ``RELEASELAB_SERVER_URL`` e ``RELEASELAB_SERVER_TOKEN``. Todo método levanta
    ``ReleaseLabError`` quando o servidor recusa o pedido ou não responde.
    """

    def __init__(
        self,
        url: Optional[str] = None,
        token: Optional[str] = None,
        *,
        timeout: float = 30,
        allow_http: bool = False,
    ) -> None:
        url = url or os.environ.get("RELEASELAB_SERVER_URL", "")
        self._token = token or os.environ.get("RELEASELAB_SERVER_TOKEN", "")
        self._timeout = timeout
        parts = urlsplit(url)
        if parts.scheme not in ("http", "https") or not parts.hostname:
            raise ReleaseLabError("informe o endereço do servidor em url ou em RELEASELAB_SERVER_URL")
        if not self._token:
            raise ReleaseLabError("informe o token em token ou em RELEASELAB_SERVER_TOKEN")
        if parts.scheme == "http" and parts.hostname not in ("localhost", "127.0.0.1", "::1") and not allow_http:
            raise ReleaseLabError("o servidor precisa usar https://: o token seria enviado sem proteção")
        self._base = url.rstrip("/")

    def overview(self, *, days: Optional[int] = None, project: Optional[str] = None) -> "Overview":
        """Resume os últimos dias: releases analisadas, cenários e regressões abertas."""
        return self._json("GET", "/v1/overview", {"days": days, "project": project})

    def projects(self, *, days: Optional[int] = None) -> "List[Project]":
        """Lista os projetos com as versões em uso no período."""
        return self._json("GET", "/v1/projects", {"days": days})

    def releases(
        self,
        *,
        project: Optional[str] = None,
        verdict: Optional[str] = None,
        branch: Optional[str] = None,
        pull: Optional[int] = None,
        before: Optional[str] = None,
        limit: Optional[int] = None,
    ) -> "List[Release]":
        """Lista as análises, da mais recente à mais antiga. Para continuar, passe em ``before`` o último ``startedAt``."""
        query = {"project": project, "verdict": verdict, "branch": branch, "pull": pull, "before": before, "limit": limit}
        return self._json("GET", "/v1/releases", query)

    def release(self, id: str) -> "ReleaseDetail":
        """Traz uma análise com o relatório completo."""
        return self._json("GET", f"/v1/releases/{quote(id, safe='')}")

    def delete_release(self, id: str) -> None:
        """Apaga uma análise e as evidências dela. Exige um token admin."""
        self._send("DELETE", f"/v1/releases/{quote(id, safe='')}")

    def evidence(self, release_id: str, path: str) -> bytes:
        """Baixa um arquivo de evidência, pelo ``path`` que está no relatório."""
        return self._send("GET", f"/v1/releases/{quote(release_id, safe='')}/{quote(path)}")

    def start_run(
        self,
        project: str,
        *,
        a: Optional[str] = None,
        b: Optional[str] = None,
        profile: Optional[str] = None,
        scenario: Optional[str] = None,
    ) -> "Run":
        """Pede ao servidor que teste um projeto que ele tem declarado."""
        body = {"project": project, "a": a, "b": b, "profile": profile, "scenario": scenario}
        return self._json("POST", "/v1/runs", body={k: v for k, v in body.items() if v is not None})

    def runs(self, *, project: Optional[str] = None, limit: Optional[int] = None) -> "List[Run]":
        """Lista as execuções pedidas ao servidor."""
        return self._json("GET", "/v1/runs", {"project": project, "limit": limit})

    def run_status(self, id: str) -> "Run":
        """Diz em que estado está uma execução."""
        return self._json("GET", f"/v1/runs/{quote(id, safe='')}")

    def run_log(self, id: str) -> str:
        """Traz o progresso de uma execução, como o comando mostraria no terminal."""
        return self._send("GET", f"/v1/runs/{quote(id, safe='')}/log").decode("utf-8", "replace")

    def cancel_run(self, id: str) -> "Run":
        """Tira da fila ou interrompe uma execução. Não muda uma que já terminou."""
        return self._json("POST", f"/v1/runs/{quote(id, safe='')}/cancel")

    def wait(self, id: str, *, timeout: float = 1800, interval: float = 2) -> "Run":
        """Espera uma execução terminar. ``done`` diz que há um resultado, não que ele foi aprovado."""
        deadline = time.monotonic() + timeout
        while True:
            run = self.run_status(id)
            if run["status"] not in ("queued", "running"):
                return run
            if time.monotonic() >= deadline:
                raise ReleaseLabError(f"a execução {id} não terminou em {timeout:g} segundos")
            time.sleep(interval)

    def gate(self, project: str, candidate: str, *, baseline: Optional[str] = None) -> "Gate":
        """Pergunta se a candidata, um commit ou digest de imagem, pode ser publicada.

        Uma candidata reprovada volta com ``approved`` falso. Uma que nunca foi testada levanta
        ``ReleaseLabError`` com ``status`` 404: a falta de resultado não é uma aprovação.
        """
        path = f"/v1/projects/{quote(project, safe='')}/gates/{quote(candidate, safe='')}"
        return json.loads(self._send("GET", path, {"baseline": baseline}, accept=409))

    def _json(self, method: str, path: str, query: Any = None, body: Any = None) -> Any:
        return json.loads(self._send(method, path, query, body))

    def _send(self, method: str, path: str, query: Any = None, body: Any = None, accept: int = 0) -> bytes:
        query = urlencode({k: v for k, v in (query or {}).items() if v is not None})
        request = urllib.request.Request(
            self._base + path + ("?" + query if query else ""),
            data=None if body is None else json.dumps(body).encode(),
            method=method,
            headers={
                "Authorization": f"Bearer {self._token}",
                "Content-Type": "application/json",
                "User-Agent": "releaselab-python",
            },
        )
        try:
            with _http.open(request, timeout=self._timeout) as response:
                return response.read()
        except urllib.error.HTTPError as error:
            content = error.read()
            if error.code == accept:
                return content
            try:
                message = json.loads(content)["error"]
            except (ValueError, KeyError, TypeError):
                message = error.reason
            raise ReleaseLabError(f"o servidor respondeu HTTP {error.code}: {message}", error.code) from None
        except OSError as error:
            reason = getattr(error, "reason", error)
            raise ReleaseLabError(f"não foi possível falar com o servidor: {reason}") from error
