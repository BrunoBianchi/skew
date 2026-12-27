"""O agente com o motor de verdade e respostas prontas: a correção certa passa, a errada não. Precisa de RELEASELAB_BIN,
de `npm ci` em examples/ e do Chromium do Playwright."""

from __future__ import annotations

import os
import subprocess
from pathlib import Path

import pytest

from cases import CASES
from conftest import answer, proposal, settings
from releaselab_agent import diagnose

BINARY = os.environ.get("RELEASELAB_BIN", "")
pytestmark = pytest.mark.skipif(not BINARY, reason="defina RELEASELAB_BIN com o caminho do releaselab")


def failed(name: str, root: Path) -> str:
    config = str(CASES[name].write(root / "projeto"))
    done = subprocess.run([BINARY, "run", "-c", config], capture_output=True, text=True)
    assert done.returncode == 1, done.stdout + done.stderr
    return config


def test_versions_in_folders(tmp_path: Path) -> None:
    config = failed("estoque", tmp_path)
    proof = [{"version": "B", "path": "estoque/v2/server.js", "quote": "const amount = body.quantity;"}]
    wrong = {"path": "estoque/v2/server.js", "old": "'campo quantity ausente'", "new": "'falta quantity'"}
    right = {"path": "estoque/v2/server.js", "old": "= body.quantity;", "new": "= body.quantity ?? body.quantidade;"}
    s = settings(answer(citations=proof), proposal(wrong), proposal(right), binary=BINARY)
    result = diagnose(config, approve=lambda patch: True, settings=s)
    assert result.state["trials"] == 2 and result.state["verification"]["verdict"] == "PASS"
    assert "+      const amount = body.quantity ?? body.quantidade;" in result.patch


def test_versions_in_git(tmp_path: Path) -> None:
    config = failed("rota", tmp_path)
    proof = [
        {"version": "A", "path": "server.js", "quote": "await fetch('/api/salvar', {"},
        {"version": "B", "path": "server.js", "quote": "if (route === 'POST /api/pedidos') {"},
    ]
    both = "if (['POST /api/pedidos', 'POST /api/salvar'].includes(route)) {"
    fix = {"path": "server.js", "old": "if (route === 'POST /api/pedidos') {", "new": both}
    s = settings(answer(pattern="route", citations=proof), proposal(fix), binary=BINARY)
    result = diagnose(config, approve=lambda patch: True, settings=s)
    assert result.state["verification"]["verdict"] == "PASS"
