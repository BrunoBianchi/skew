from __future__ import annotations

import pytest

from conftest import Project, commit, git
from releaselab_agent.repo import MASK, AgentError, Change, Tree, redact

TOKEN = "ghp_" + "a1B2" * 10
KEY = "-----BEGIN RSA PRIVATE KEY-----\nMIIE\nabcd\n-----END RSA PRIVATE KEY-----"


def test_secrets_never_leave(project: Project) -> None:
    commit(project.root, "segredos", {
        ".env.production": "SENHA=1", ".env.example": "SENHA=", "chave.pem": KEY, "infra/prod.tfvars": "x=1",
        "src/config.js": f"const token = '{TOKEN}';\nconst url = 'postgres://app:segredo@db/loja';\n",
        "src/chave.js": f"const k = `{KEY}`;\nfim();\n",
    })  # fmt: skip
    (project.root / ".env").write_text("SENHA=1")
    for tree in (Tree("B", project.root), Tree("B", project.root, git(project.root, "rev-parse", "HEAD"))):
        hidden = {".env", ".env.production", "chave.pem", "infra/prod.tfvars"}
        assert not hidden & tree.files
        assert ".env.example" in tree.files
        config = tree.read("src/config.js") or ""
        assert TOKEN not in config and "segredo" not in config and MASK in config
        assert (tree.read("src/chave.js") or "").splitlines()[4] == "fim();"  # as linhas não mudam de número
        assert [h.line for h in tree.search("fim")] == [5]
        assert TOKEN not in "".join(h.text for h in tree.search("token"))


@pytest.mark.parametrize(
    "text", ["sk-ant-api03-" + "x" * 30, "rl_" + "x" * 43, "AKIA" + "A" * 16, "xoxb-1234567890-abc", TOKEN]
)
def test_redact(text: str) -> None:
    assert redact(f"antes {text} depois") == f"antes {MASK} depois"


@pytest.mark.parametrize(
    "text", ["class='risk-assessment-panel-header-row'", "url_da_api_de_pedidos_que_e_bem_comprida"]
)
def test_common_names_are_not_credentials(text: str) -> None:
    assert redact(text) == text


def test_only_what_git_knows(project: Project) -> None:
    outside = project.root.parent / "fora.txt"
    outside.write_text("fora")
    (project.root / "link.txt").symlink_to(outside)
    (project.root / "node_modules").mkdir()
    (project.root / "node_modules/pacote.js").write_text("quantity")
    (project.root / "novo.js").write_text("quantity\n")
    (project.root / "binario.js").write_bytes(b"a\0b")
    tree = Tree("B", project.root)
    assert {"novo.js", "server.js"} <= tree.files
    assert not {"link.txt", "node_modules/pacote.js", "../fora.txt"} & tree.files
    assert tree.find("../fora.txt") == "" and tree.read("../fora.txt") is None
    assert tree.read("binario.js") is None
    assert {h.path for h in tree.search("quantity")} == {"novo.js", "server.js"}
    git(project.root, "add", "link.txt")
    git(project.root, "commit", "--quiet", "-m", "link")
    assert "link.txt" not in Tree("B", project.root, "HEAD").files


def test_change_between_commits(project: Project) -> None:
    change = Change(Tree("A", project.root, project.a), Tree("B", project.root, project.b))
    assert change.files == {"server.js": ("server.js", "server.js")}
    assert "-  if (!Number.isInteger(body.quantidade)) {" in change.diff("server.js")
    assert "server.js  +4 -4" in change.summary() or "server.js  +" in change.summary()


def test_change_against_the_working_tree(project: Project) -> None:
    (project.root / "server.js").write_text("outro\n")
    (project.root / "novo.js").write_text("novo\n")
    change = Change(Tree("A", project.root, project.b), Tree("B", project.root))
    assert change.files == {"novo.js": ("", "novo.js"), "server.js": ("server.js", "server.js")}
    assert "+novo" in change.diff("novo.js")


def test_versions_side_by_side(project: Project) -> None:
    commit(
        project.root, "lado a lado", {"v1/a.js": "um\n", "v2/a.js": "dois\n", "v1/igual.js": "x", "v2/igual.js": "x"}
    )
    a = Tree("A", project.root, prefix="v1", hidden="v2")
    b = Tree("B", project.root, prefix="v2", hidden="v1")
    assert "v2/a.js" not in a.files and "v1/a.js" not in b.files
    assert a.find("a.js") == "v1/a.js"
    assert Change(a, b).files == {"a.js": ("v1/a.js", "v2/a.js")}


def test_same_code(project: Project) -> None:
    tree = Tree("A", project.root)
    assert "é o mesmo" in Change(tree, Tree("B", project.root)).summary()


def test_git_errors_are_readable(project: Project) -> None:
    with pytest.raises(AgentError, match="git ls-tree"):
        _ = Tree("A", project.root, "nao-existe").files
