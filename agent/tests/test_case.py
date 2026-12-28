from __future__ import annotations

import pytest

from conftest import Project, report
from releaselab_agent.case import Case
from releaselab_agent.repo import AgentError, NothingFailed


def test_describes_what_happened(project: Project) -> None:
    case = Case.load(project.config)
    text = case.describe()
    assert case.verdict == "TRANSITION_REGRESSION" and case.transition == "A-B"
    assert '[B] POST /api/orders → HTTP 400 | enviado: {"quantidade":10} | recebido:' in text
    assert "A-A (PASS):" in text and 'enviado: {"quantity":10}' in text
    assert "## releaselab.yml" in text and "## tests/pedido.spec.ts" in text
    assert {"/api/orders", "orders", "quantidade", "campo quantity ausente"} <= set(case.terms())


def test_a_failing_control_explains_more(project: Project) -> None:
    project.write(report(project.a, project.b, "FAIL"))
    case = Case.load(project.config)
    assert case.transition == "B-B" and "B não salva nem sozinha" in case.describe()


def test_credentials_in_the_report_are_masked(project: Project) -> None:
    data = report(project.a, project.b)
    event = data["scenarios"][0]["cells"][2]["runs"][0]["timeline"][2]
    event["requestBody"] = '{"token":"ghp_' + "a" * 36 + '"}'
    project.write(data)
    assert "ghp_" not in Case.load(project.config).describe()


def test_images_need_a_commit(project: Project) -> None:
    project.write(report("sha256:" + "a" * 64, "sha256:" + "b" * 64, source="image"))
    case = Case.load(project.config)
    assert set(case.trees) == {"B"} and "--code-a" in case.missing() and case.change is None
    named = Case.load(project.config, code_a=project.a, code_b=project.b)
    assert named.missing() == "" and named.change and list(named.change.files) == ["server.js"]


def test_a_commit_that_is_not_here(project: Project) -> None:
    project.write(report("f" * 40, project.b))
    assert "versão A não está disponível" in Case.load(project.config).missing()
    assert "versão A" in Case.load(project.config, code_a="--output=/tmp/x").missing()  # nunca vira opção do git


def test_nothing_to_explain(project: Project) -> None:
    data = report(project.a, project.b)
    data["scenarios"][0]["verdict"] = "PASS"
    project.write(data)
    for scenario in ("", "pedido"):
        with pytest.raises(NothingFailed, match="não há falha"):
            Case.load(project.config, scenario=scenario)


def test_readable_errors(project: Project) -> None:
    with pytest.raises(AgentError, match="não encontrei"):
        Case.load(str(project.root / "outro.yml"))
    with pytest.raises(AgentError, match="rode releaselab run"):
        Case.load(project.config, report=str(project.root / "vazio"))
    with pytest.raises(AgentError, match="não está no relatório"):
        Case.load(project.config, scenario="outro")
    project.write(report(project.a, project.b) | {"schemaVersion": 2})
    with pytest.raises(AgentError, match="formato 2"):
        Case.load(project.config)
