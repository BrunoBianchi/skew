from __future__ import annotations

import json
from typing import Any

import pytest
from langchain_core.messages import AIMessage

from conftest import Project, Scripted, answer, proposal, report
from releaselab_agent import cli


@pytest.fixture
def replies(monkeypatch: pytest.MonkeyPatch) -> list[AIMessage]:
    queue: list[AIMessage] = []
    monkeypatch.setattr(cli, "chat_model", lambda *args: Scripted(replies=queue))
    return queue


def test_writes_the_files(project: Project, replies: list[AIMessage], capsys: pytest.CaptureFixture[str]) -> None:
    replies += [answer(), proposal()]
    assert cli.main(["diagnose", "-c", project.config]) == 0
    out, err = capsys.readouterr()
    folder = project.root / ".releaselab" / "diagnostico"
    assert out.startswith("## Por que pedido terminou em TRANSITION_REGRESSION")
    assert (folder / "summary.md").read_text() == out.removesuffix("\n")
    assert "body.quantidade" in (folder / "correcao.patch").read_text()
    assert json.loads((folder / "diagnostico.json").read_text())["diagnosis"]["pattern"] == "request"
    assert "git apply .releaselab/diagnostico/correcao.patch" in err
    replies[:] = [answer(pattern="regression")]
    assert cli.main(["diagnose", "-c", project.config, "--format", "json"]) == 0
    assert json.loads(capsys.readouterr().out)["verdict"] == "TRANSITION_REGRESSION"
    assert not (folder / "correcao.patch").exists()  # a correção anterior não vale mais


def test_exit_codes(project: Project, replies: list[AIMessage], capsys: pytest.CaptureFixture[str]) -> None:
    assert cli.main(["diagnose", "-c", str(project.root / "nada.yml")]) == 2
    replies += [AIMessage("", response_metadata={"stop_reason": "max_tokens"})] * 2
    assert cli.main(["diagnose", "-c", project.config]) == 1
    assert "sem explicação" in capsys.readouterr().out
    data = report(project.a, project.b)
    data["scenarios"][0]["verdict"] = "PASS"
    project.write(data)
    assert cli.main(["diagnose", "-c", project.config]) == 0


def test_a_provider_error_is_one_line(project: Project, monkeypatch: pytest.MonkeyPatch, capsys: Any) -> None:
    def broken(*args: str) -> None:
        raise RuntimeError("chave inválida")

    monkeypatch.setattr(cli, "chat_model", broken)
    assert cli.main(["diagnose", "-c", project.config]) == 2
    assert "RuntimeError: chave inválida" in capsys.readouterr().err


def test_verify_asks_first(project: Project, replies: list[AIMessage], capsys: pytest.CaptureFixture[str]) -> None:
    replies += [answer(), proposal()]
    assert cli.main(["diagnose", "-c", project.config, "--verify"]) == 0
    assert "use --yes" in capsys.readouterr().err
