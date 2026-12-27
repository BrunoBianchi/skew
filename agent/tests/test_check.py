from __future__ import annotations

import subprocess

import pytest
import yaml

from conftest import CONFIG, FIX, Project, diagnosis
from releaselab_agent import check
from releaselab_agent.case import Case
from releaselab_agent.schemas import Diagnosis, Edit


@pytest.fixture
def case(project: Project) -> Case:
    return Case.load(project.config)


@pytest.mark.parametrize(
    ("quote", "line"),
    [
        ("if (!Number.isInteger(body.quantity)) {", 7),
        ("if (!Number.isInteger(body.quantity))\n    {  return", 7),  # espaços não contam
        ("7|   if (!Number.isInteger(body.quantity)) {\n8|     return [400,", 7),  # nem o número que a leitura põe
        ("if (!Number.isInteger(body.qty)) {", 0),
        ("if (", 0),  # curto demais para provar alguma coisa
    ],
)
def test_locate(case: Case, quote: str, line: int) -> None:
    assert check.locate(case.trees["B"].read("server.js") or "", quote) == line


def test_invented_citations_lower_the_confidence(case: Case) -> None:
    good, bad = diagnosis()["citations"][0], {"version": "B", "path": "server.js", "quote": "if (body.inventado) {"}
    d = Diagnosis(**diagnosis(citations=[good, bad]))
    assert "não está no arquivo" in check.check_diagnosis(case.trees, d)[0]
    assert [c.path for c in check.settle(case.trees, d).citations] == ["server.js"]
    alone = Diagnosis(**diagnosis(citations=[bad]))
    assert check.settle(case.trees, alone).confidence == "baixa"
    assert check.check_diagnosis(case.trees, Diagnosis(**diagnosis(citations=[]))) == ["nenhuma prova foi citada"]


def test_no_high_confidence_with_half_of_the_code(case: Case) -> None:
    only_b = {"B": case.trees["B"]}
    d = Diagnosis(**diagnosis())
    assert "não há código da versão A" in check.check_diagnosis(only_b, d)[0]
    assert check.settle(only_b, d).confidence == "media"


def test_patch_applies(case: Case) -> None:
    files, problems = check.apply(case, [Edit(**FIX), Edit(path="lib/novo.js", old="", new="export default 1;")])
    assert not problems and set(files) == {"server.js", "lib/novo.js"}
    patch = check.patch(case, files)
    assert "+  body.quantity ??= body.quantidade;" in patch
    subprocess.run(["git", "-C", case.root, "apply", "--check"], input=patch.encode(), check=True)


def edit(path: str, old: str = "", new: str = "x\n") -> Edit:
    return Edit(path=path, old=old, new=new)


@pytest.mark.parametrize(
    ("change", "reason"),
    [
        (edit("tests/pedido.spec.ts", "test("), "é um teste"),
        (edit("src/pedido.test.ts"), "é um teste"),
        (edit("tests/novo.py"), "é um teste"),
        (edit("conftest.py"), "é um teste"),
        (edit("playwright.config.ts"), "é um teste"),
        (edit(".github/workflows/deploy.yml"), "não faz parte da correção"),
        (edit("node_modules/pacote/index.js"), "não faz parte da correção"),
        (edit("../fora.js"), "dentro do repositório"),
        (edit("/etc/passwd"), "dentro do repositório"),
        (edit(".env"), "ignorado pelo git"),
        (edit("server.js"), "já existe"),
        (edit("outro.js", "a", "b"), "não existe na versão B"),
        (edit("server.js", "não está lá", "b"), "aparece 0 vezes"),
        (edit("server.js", "body", "b"), "vezes no arquivo"),
        (edit("server.js", FIX["old"], FIX["old"]), "são iguais"),
        (edit("app.py", "", "def f(:\n"), "deixa de ser válido"),
        (edit("dados.json", "", "{"), "deixa de ser válido"),
    ],
)
def test_edits_that_are_refused(case: Case, change: Edit, reason: str) -> None:
    (case.root / ".env").write_text("SENHA=1")
    _, problems = check.apply(case, [change])
    assert len(problems) == 1 and reason in problems[0]


@pytest.mark.parametrize(
    ("old", "new", "ok"),
    [
        ("env: { MODO: teste }", "env: { MODO: teste, SECRET_KEY: fixa }", True),
        ("B: { git: HEAD }", "B: { git: HEAD, build: npm run build -- --keep }", True),
        ("B: { git: HEAD }", "B: { git: main }", False),
        ("A: { git: auto }", "A: { git: auto, build: 'true' }", False),
        ("start: node server.js", "start: node outro.js", False),
        ("- { id: pedido, test: tests/pedido.spec.ts }", "- { id: pedido, test: tests/outro.spec.ts }", False),
        ("project: loja", "project: loja\npolicy: { allow: [TRANSITION_REGRESSION] }", False),
    ],
)
def test_the_configuration_can_only_follow_the_deploy(case: Case, old: str, new: str, ok: bool) -> None:
    assert yaml.safe_load(CONFIG.replace(old, new)) != yaml.safe_load(CONFIG)
    _, problems = check.apply(case, [edit("releaselab.yml", old, new)])
    assert (not problems) == ok, problems


def test_version_a_is_already_live(project: Project) -> None:
    from conftest import commit, report

    side = CONFIG.replace("{ git: auto }", "{ path: v1 }").replace("{ git: HEAD }", "{ path: v2 }")
    commit(project.root, "lado a lado", {"releaselab.yml": side, "v1/s.js": "um();\n", "v2/s.js": "dois();\n"})
    data = report("", "", source="path")
    data["versions"]["A"]["ref"], data["versions"]["B"]["ref"] = "v1", "v2"
    project.write(data)
    case = Case.load(project.config)
    _, problems = check.apply(case, [edit("v1/s.js", "um();", "dois();")])
    assert "já está no ar" in problems[0]
    files, problems = check.apply(case, [edit("s.js", "dois();", "um();")])  # relativo à pasta da aplicação
    assert files == {"v2/s.js": "um();\n"} and not problems


def test_limits(case: Case) -> None:
    many = [edit(f"src/{n}.js") for n in range(7)]
    assert "o limite é 6" in check.apply(case, many)[1][0]
    assert "o limite é 200" in check.check_patch(case, "+x\n" * 201)[0]
