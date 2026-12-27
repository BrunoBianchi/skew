"""Fixture ``release`` para testes escritos com pytest-playwright.

``releaselab run`` carrega este plugin sozinho. Instalar o pacote serve para o mesmo teste continuar rodando
na suíte normal, onde a troca de versão não faz nada, e para o editor reconhecer os tipos.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any, Dict, Iterator, List, Set, cast

import pytest

from releaselab._release import ActiveRelease, Release

_RESULT = "releaselab-result"


def _active() -> bool:
    return "RELEASELAB_CONTROL_URL" in os.environ


@pytest.fixture
def release(request: pytest.FixtureRequest) -> Iterator[Release]:
    """Simula um deploy no meio do teste."""
    if not _active():
        yield Release()
        return
    result = cast("_Result", request.config.pluginmanager.get_plugin(_RESULT))
    active = ActiveRelease(request.getfixturevalue("page"), result.path.parent, result.attachments)
    yield active
    active.screenshot("releaselab-final")


@pytest.hookimpl(tryfirst=True)
def pytest_cmdline_main(config: pytest.Config) -> None:
    # O cenário é um teste, executado uma vez: repetir e isolar é papel do runner.
    if _active():
        for option, value in {"numprocesses": 0, "dist": "no", "tx": [], "reruns": 0}.items():
            if hasattr(config.option, option):
                setattr(config.option, option, value)


def pytest_configure(config: pytest.Config) -> None:
    if _active():
        from releaselab import _fixtures

        config.pluginmanager.register(_fixtures, "releaselab-fixtures")
        config.pluginmanager.register(_Result(Path(os.environ["RELEASELAB_RESULT_FILE"])), _RESULT)


class _Result:
    """Resume a sessão no arquivo que o runner lê."""

    def __init__(self, path: Path) -> None:
        self.path = path
        self.attachments: List[Dict[str, str]] = []
        self.error = ""
        self.ran: Set[str] = set()
        self.failed: Set[str] = set()

    def pytest_runtest_logreport(self, report: pytest.TestReport) -> None:
        skipped = report.skipped and not hasattr(report, "wasxfail")
        if report.failed or (report.when == "call" and not skipped):
            self.ran.add(report.nodeid)
        if report.failed:
            self.failed.add(report.nodeid)
            self._explain(report)

    def pytest_collectreport(self, report: pytest.CollectReport) -> None:
        if report.failed:
            self._explain(report)

    def _explain(self, report: Any) -> None:
        if self.error:
            return
        crash = getattr(report.longrepr, "reprcrash", None)
        text = crash.message if crash else str(report.longrepr)
        # Em um arquivo que não importa, o motivo está nas linhas marcadas com "E" no fim do traceback.
        reason = [line[1:].strip() for line in text.splitlines() if line.startswith("E ")]
        self.error = "\n".join(reason) or text

    def pytest_unconfigure(self) -> None:
        self.path.write_text(
            json.dumps(
                {
                    "ran": len(self.ran),
                    "failed": len(self.failed),
                    "error": self.error,
                    "attachments": self.attachments,
                }
            ),
            encoding="utf-8",
        )
