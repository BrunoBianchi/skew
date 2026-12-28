"""O objeto ``release`` que o teste recebe."""

from __future__ import annotations

import json
import os
import signal
import urllib.error
import urllib.request
from contextlib import contextmanager
from pathlib import Path
from typing import TYPE_CHECKING, Any, Dict, Iterator, List, Optional
from urllib.parse import urlsplit

if TYPE_CHECKING:
    from playwright.sync_api import Page

# O canal de controle é local: um proxy de saída configurado no ambiente não pode interceptá-lo.
_http = urllib.request.build_opener(urllib.request.ProxyHandler({}))


class Release:
    """Simula um deploy no meio do teste. Fora do ReleaseLab, a troca não faz nada."""

    #: ``True`` quando o teste roda por ``releaselab run``; ``False`` na suíte normal.
    active: bool = False

    def switch_to(self, version: str) -> None:
        """Checkpoint: a versão B sobe e passa a atender a mesma origem, sem recarregar a página.

        Só ``"B"`` é aceito. Nos controles A-A e B-B a versão não muda.
        """

    def read_only_probe(self, name: str) -> Any:
        """Executa uma verificação declarada em ``probes`` no releaselab.yml e devolve o valor."""
        raise RuntimeError(
            f'ReleaseLab: a probe "{name}" só existe em "releaselab run". '
            "Proteja a chamada com release.active."
        )


class ActiveRelease(Release):
    """A versão que conversa com o runner."""

    active = True

    def __init__(self, page: "Page", output: Path, attachments: List[Dict[str, str]]) -> None:
        self._page = page
        self._output = output
        self._attachments = attachments
        call("/begin")
        page.context.on("console", self._on_console)
        page.context.on("weberror", self._on_page_error)
        page.context.on("requestfailed", self._on_request_failed)

    def switch_to(self, version: str) -> None:
        self.screenshot("releaselab-checkpoint")
        # Subir a versão B não deve consumir o tempo da jornada.
        with _paused_timeout():
            call("/switch", {"to": version})

    def read_only_probe(self, name: str) -> Any:
        return call("/probe", {"name": name})["value"]

    def screenshot(self, name: str) -> None:
        from playwright.sync_api import Error

        path = self._output / f"{name}.png"
        try:
            self._page.screenshot(path=path, timeout=5000)
        except Error:
            return  # A página pode já ter sido fechada pelo teste.
        self._attachments.append({"name": name, "contentType": "image/png", "path": str(path)})

    def _on_console(self, message: Any) -> None:
        if message.type == "error":
            self._report("console", message.text)

    def _on_page_error(self, event: Any) -> None:
        error = event.error
        self._report("pageerror", f"{error.name}: {error.message}" if error.name else error.message)

    def _on_request_failed(self, request: Any) -> None:
        reason = request.failure or ""
        # ERR_ABORTED é o navegador desistindo sozinho, por exemplo ao navegar.
        if "ERR_ABORTED" not in reason:
            path = urlsplit(request.url).path
            self._report("requestfailed", f"{request.method} {path}: {reason}")

    def _report(self, kind: str, message: str) -> None:
        try:
            call("/event", {"kind": kind, "message": message})
        except (RuntimeError, OSError):
            pass  # Uma observação perdida não pode derrubar o teste.


def call(path: str, body: Optional[Dict[str, Any]] = None) -> Any:
    """Chama a API de controle do runner."""
    request = urllib.request.Request(
        os.environ["RELEASELAB_CONTROL_URL"] + path,
        data=json.dumps(body or {}).encode(),
        headers={
            "Content-Type": "application/json",
            "X-Releaselab-Token": os.environ["RELEASELAB_CONTROL_TOKEN"],
        },
    )
    try:
        with _http.open(request) as response:
            return json.load(response)
    except urllib.error.HTTPError as error:
        raise RuntimeError(f"ReleaseLab: {json.load(error)['error']}") from None


@contextmanager
def _paused_timeout() -> Iterator[None]:
    """Congela o limite do pytest-timeout, que usa este mesmo alarme do sistema."""
    remaining = signal.setitimer(signal.ITIMER_REAL, 0)
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, *remaining)
