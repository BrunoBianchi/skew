from __future__ import annotations

import json
import os
import re
import stat
from pathlib import Path
from typing import Any

import pytest
from langchain_core.messages import AIMessage
from langgraph.graph import START, StateGraph

from conftest import FIX, Project, Scripted, answer, call, commit, proposal, report, settings
from releaselab_agent import Request, Settings, State, build, diagnose

BAD = [{"version": "B", "path": "server.js", "quote": "if (body.inventado === true) {"}]


def model(s: Settings) -> Scripted:
    assert isinstance(s.model, Scripted)
    return s.model


def test_explains_and_proposes(project: Project) -> None:
    s = settings(call("read_file", version="B", path="server.js"), answer(), proposal())
    result = diagnose(project.config, settings=s)
    assert result.diagnosis and result.diagnosis.pattern == "request" and result.diagnosis.confidence == "alta"
    assert "+  body.quantity ??= body.quantidade" in result.patch
    assert (project.root / "server.js").read_text() == project_server(project)  # nada mudou no projeto
    first = model(s).seen[0]
    assert "release-investigator" not in first[0].text and "Você investiga por que uma jornada quebrou" in first[0].text
    assert "campo quantity ausente" in first[1].text and "# " in first[1].text
    tool = model(s).seen[1][-1]
    assert tool.text.startswith("B:server.js\n1| import http")


def project_server(project: Project) -> str:
    import subprocess

    done = subprocess.run(["git", "-C", project.root, "show", "HEAD:server.js"], capture_output=True, text=True)
    return done.stdout


def test_wrong_citations_go_back_to_the_model(project: Project) -> None:
    s = settings(answer(citations=BAD), answer(), proposal())
    result = diagnose(project.config, settings=s)
    assert result.diagnosis and result.diagnosis.confidence == "alta"
    second = model(s).seen[1]
    assert "não está no arquivo" in second[-1].text
    assert [m.id for m in second[1:3]] == [m.id for m in model(s).seen[0][1:]] + ["m1"]  # a conversa só cresce


def test_without_proof_there_is_no_fix(project: Project) -> None:
    result = diagnose(project.config, settings=settings(answer(citations=BAD), answer(citations=BAD)))
    assert result.diagnosis and result.diagnosis.confidence == "baixa" and not result.diagnosis.citations
    assert result.patch == ""


@pytest.mark.parametrize("pattern", ["regression", "test-problem"])
def test_no_fix_when_it_is_not_skew(project: Project, pattern: str) -> None:
    assert diagnose(project.config, settings=settings(answer(pattern=pattern))).patch == ""


def test_only_explains_on_request(project: Project) -> None:
    assert diagnose(project.config, propose=False, settings=settings(answer())).patch == ""


def test_a_bad_patch_goes_back_and_then_is_dropped(project: Project) -> None:
    wrong = {"path": "tests/pedido.spec.ts", "old": "test(", "new": "test.skip("}
    s = settings(answer(), proposal(wrong), proposal())
    assert "body.quantidade" in diagnose(project.config, settings=s).patch
    assert "é um teste" in model(s).seen[2][-1].text
    result = diagnose(project.config, settings=settings(answer(), proposal(wrong), proposal(wrong)))
    assert result.patch == "" and "descartada" in result.markdown


def test_no_safe_fix(project: Project) -> None:
    none = call("Proposal", edits=[], note="A chave vazou; é preciso decidir o prazo.")
    result = diagnose(project.config, settings=settings(answer(), none))
    assert result.patch == "" and "A chave vazou" in result.markdown


def engine(folder: Path, *verdicts: str, a: str = "a", b: str = "b") -> str:
    """Um motor falso: guarda como foi chamado e responde os vereditos na ordem."""
    for n, verdict in enumerate(verdicts):
        (folder / f"{n}.json").write_text(json.dumps(report(a, b, verdict)))
    file = folder / "releaselab"
    file.write_text(f"""#!/bin/sh
n=$(ls {folder}/*.args 2>/dev/null | wc -l)
echo "$@" > {folder}/$n.args
env > {folder}/$n.env
cat server.js > {folder}/$n.server
git log -1 --format=%H > {folder}/$n.head
while [ "$1" != --out ]; do shift; done
[ -f {folder}/$n.json ] || exit 3
mkdir -p "$2" && cp {folder}/$n.json "$2/report.json"
""")
    file.chmod(file.stat().st_mode | stat.S_IXUSR)
    return str(file)


def test_reports_each_step_when_it_starts(project: Project, tmp_path: Path) -> None:
    steps: list[str] = []
    s = settings(answer(), proposal(), binary=engine(tmp_path, "PASS"))
    diagnose(project.config, approve=lambda patch: not steps.append("?"), settings=s, progress=steps.append)
    # approve começa duas vezes: ao perguntar e ao receber a resposta.
    assert steps == ["retrieve", "investigate", "review", "propose", "approve", "?", "approve", "trial"]


def test_the_engine_confirms(project: Project, tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    secrets = ("ANTHROPIC_API_KEY", "RELEASELAB_SERVER_TOKEN", "GITHUB_TOKEN", "LANGSMITH_API_KEY", "MEU_SECRET")
    for name in secrets:
        monkeypatch.setenv(name, "segredo-de-quem-chamou")
    asked: list[str] = []
    s = settings(answer(), proposal(), binary=engine(tmp_path, "PASS"))
    result = diagnose(project.config, approve=lambda patch: not asked.append(patch), settings=s)
    assert result.state["verification"]["verdict"] == "PASS" and asked == [result.patch]
    assert "o motor respondeu **PASS**" in result.markdown
    args = (tmp_path / "0.args").read_text().split()
    assert args[args.index("--scenario") + 1] == "pedido" and args[args.index("--a") + 1] == project.a
    assert args[args.index("--b") + 1] == (tmp_path / "0.head").read_text().strip() != project.b
    assert "body.quantidade" in (tmp_path / "0.server").read_text()
    assert "body.quantidade" not in (project.root / "server.js").read_text()
    assert "segredo-de-quem-chamou" not in (tmp_path / "0.env").read_text()
    assert not Path(args[args.index("--out") + 1]).exists()  # a cópia foi apagada


def test_learns_from_a_failed_trial(project: Project, tmp_path: Path) -> None:
    other = {**FIX, "new": FIX["new"].replace("2.2", "2.3")}
    s = settings(answer(), proposal(), proposal(other), binary=engine(tmp_path, "TRANSITION_REGRESSION", "PASS"))
    result = diagnose(project.config, approve=lambda patch: True, settings=s)
    assert result.state["verification"]["verdict"] == "PASS" and "2.3" in result.patch
    assert "o motor respondeu TRANSITION_REGRESSION" in model(s).seen[2][-1].text


def test_gives_up_and_says_so(project: Project, tmp_path: Path) -> None:
    binary = engine(tmp_path, "TRANSITION_REGRESSION", "TRANSITION_REGRESSION")
    s = settings(answer(), proposal(), proposal(), binary=binary)
    assert "**Não resolve.**" in diagnose(project.config, approve=lambda patch: True, settings=s).markdown


def test_an_engine_error_is_not_a_verdict(project: Project, tmp_path: Path) -> None:
    s = settings(answer(), proposal(), binary=engine(tmp_path))
    result = diagnose(project.config, approve=lambda patch: True, settings=s)
    assert "Não deu para testar" in result.markdown and "PASS" not in result.markdown


def test_nothing_runs_without_approval(project: Project, tmp_path: Path) -> None:
    s = settings(answer(), proposal(), binary=engine(tmp_path, "PASS"))
    result = diagnose(project.config, approve=lambda patch: False, settings=s)
    assert result.patch and "ainda não testada" in result.markdown and not list(tmp_path.glob("*.args"))


def test_verifies_uncommitted_work(project: Project, tmp_path: Path) -> None:
    commit(project.root, "pasta", {"releaselab.yml": (project.root / "releaselab.yml").read_text() + "# x\n"})
    (project.root / "novo.js").write_text("ainda sem commit\n")
    (project.root / "node_modules").mkdir()
    data = report(project.a, "")
    data["versions"]["B"] |= {"source": "path", "ref": "."}
    project.write(data)
    s = settings(answer(), proposal(), binary=engine(tmp_path, "PASS"))
    diagnose(project.config, approve=lambda patch: True, settings=s)
    args = (tmp_path / "0.args").read_text().split()
    assert "--b" not in args and "body.quantidade" in (tmp_path / "0.server").read_text()


def test_images_cannot_be_verified(project: Project, tmp_path: Path) -> None:
    project.write(report("sha256:" + "a" * 64, "sha256:" + "b" * 64, source="image"))
    s = settings(answer(), proposal(), binary=engine(tmp_path, "PASS"))
    result = diagnose(project.config, code_a=project.a, code_b=project.b, approve=lambda patch: True, settings=s)
    assert "Não deu para verificar" in result.markdown and not list(tmp_path.glob("*.args"))


def test_runs_inside_another_graph(project: Project) -> None:
    """O mesmo grafo serve de etapa para um agente supervisor."""
    parent = StateGraph(State, Settings, input_schema=Request)
    parent.add_node("releaselab", build())
    parent.add_edge(START, "releaselab")
    s = settings(answer(), proposal())
    out: dict[str, Any] = parent.compile().invoke({"config": project.config}, context=s)  # type: ignore[assignment]
    assert "body.quantidade" in out["patch"] and json.dumps(out["files"])


def test_the_readme_example_runs(
    project: Project, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    text = (Path(__file__).parents[1] / "README.md").read_text("utf-8")
    [example] = [block for block in re.findall(r"^```python\n(.*?)^```", text, re.M | re.S) if "create_agent" in block]
    explains, asks = (answer(), proposal()), (call("diagnose_release"), AIMessage("A causa é o campo renomeado."))
    models = iter(Scripted(replies=list(replies)) for replies in (explains, asks, explains, explains))
    monkeypatch.setattr("releaselab_agent.model.init_chat_model", lambda *_, **__: next(models))
    monkeypatch.chdir(project.root)

    names: dict[str, Any] = {}
    exec(example, names)  # noqa: S102 - é o texto do nosso README
    assert capsys.readouterr().out.count("B exige quantity") == 2

    out = names["supervisor"].invoke({"messages": [("user", "Por que o teste falhou?")]})
    assert "B exige quantity" in out["messages"][-2].content


def test_the_state_can_be_saved(project: Project) -> None:
    result = diagnose(project.config, settings=settings(answer(), proposal()))
    assert json.loads(json.dumps(result.as_dict()))["usage"]["calls"] == 2
    assert os.path.commonpath([result.case.root, project.root]) == str(project.root)
