"""Conferências feitas por código, não pelo modelo: a citação existe? A correção se aplica? Mexe só onde pode?"""

from __future__ import annotations

import ast
import json
import re
import tempfile
import textwrap
from pathlib import Path
from typing import Any

import yaml

from .case import Case
from .repo import Tree, git
from .schemas import Citation, Diagnosis, Edit

_MAX_FILES = 6
_MAX_LINES = 200
_TESTS = re.compile(
    r"(^|/)(tests?|e2e|__tests__|specs?)/|\.(spec|test)\.[cm]?[jt]sx?$|(^|/)(test_[^/]*|[^/]*_test|conftest)\.py$"
    r"|(^|/)playwright\.config\.[cm]?[jt]s$"
)
_OFF_LIMITS = re.compile(r"(^|/)(\.git|\.github|\.gitlab-ci\.yml|\.circleci|node_modules|\.venv|vendor|dist)(/|$)")
# O que o deploy de verdade também pode mudar. A versão A já está no ar.
_CONFIG_KEYS = {"build", "start", "static", "env"}


def excerpt(text: str, quote: str) -> tuple[int, str]:
    """A linha em que o trecho começa e as linhas do arquivo que o contêm, ou 0 e vazio.

    Espaços e quebras de linha não contam, nem o número que a ferramenta de leitura põe em cada linha.
    """
    words = re.sub(r"(?m)^\s*\d+\|", "", quote).split()
    found = re.search(r"\s+".join(map(re.escape, words)), text) if sum(map(len, words)) >= 6 else None
    if not found:
        return 0, ""
    first = text.count("\n", 0, found.start())
    last = text.count("\n", 0, found.end())
    return first + 1, textwrap.dedent("\n".join(text.split("\n")[first : last + 1]))


def locate(text: str, quote: str) -> int:
    return excerpt(text, quote)[0]


def check_citation(trees: dict[str, Tree], c: Citation) -> tuple[int, str]:
    """A linha da citação ou, se ela não vale, o motivo."""
    tree = trees.get(c.version)
    if not tree:
        return 0, f"não há código da versão {c.version} para citar"
    path = tree.find(c.path)
    if not path:
        return 0, f"{c.path} não existe na versão {c.version}"
    line = locate(tree.read(path) or "", c.quote)
    if not line:
        return 0, f"o trecho citado de {c.version}:{c.path} não está no arquivo; copie um trecho contínuo e exato"
    return line, ""


def check_diagnosis(trees: dict[str, Tree], d: Diagnosis) -> list[str]:
    found = [problem for _, problem in (check_citation(trees, c) for c in d.citations) if problem]
    if not d.citations and d.pattern != "test-problem" and trees:
        found.append("nenhuma prova foi citada")
    return found


def settle(trees: dict[str, Tree], d: Diagnosis) -> Diagnosis:
    """Fica só com as citações que existem. Sem nenhuma, a confiança é baixa, diga o modelo o que disser."""
    valid = [
        c.model_copy(update={"path": trees[c.version].find(c.path)})
        for c in d.citations
        if not check_citation(trees, c)[1]
    ]
    confidence = d.confidence
    if not valid and d.pattern != "test-problem":
        confidence = "baixa"
    elif len(trees) < 2 and confidence == "alta":
        confidence = "media"
    return d.model_copy(update={"citations": valid, "confidence": confidence})


def apply(case: Case, edits: list[Edit]) -> tuple[dict[str, str], list[str]]:
    """O conteúdo novo de cada arquivo alterado e os problemas encontrados."""
    tree = case.trees["B"]
    files: dict[str, str] = {}
    problems: list[str] = []
    for edit in edits:
        path = tree.find(edit.path) or edit.path.strip().removeprefix("./")
        if reason := _forbidden(case, path):
            problems.append(f"{path}: {reason}")
            continue
        current = files.get(path, tree.raw(path))
        if not edit.old:
            if current is not None or (case.root / path).exists():
                problems.append(f"{path} já existe; informe em old o trecho a trocar")
            else:
                files[path] = edit.new.rstrip("\n") + "\n"
            continue
        if current is None:
            problems.append(f"{path} não existe na versão B")
            continue
        times = current.count(edit.old)
        if times != 1:
            problems.append(f"{path}: old aparece {times} vezes no arquivo; precisa aparecer uma, igual ao original")
        elif edit.old == edit.new:
            problems.append(f"{path}: old e new são iguais")
        else:
            files[path] = current.replace(edit.old, edit.new)
    for path, text in files.items():
        if reason := _broken(case, path, tree.raw(path), text):
            problems.append(f"{path}: {reason}")
    if len(files) > _MAX_FILES:
        problems.append(f"a correção mexe em {len(files)} arquivos; o limite é {_MAX_FILES}")
    return files, problems


def _forbidden(case: Case, path: str) -> str:
    if path.startswith("/") or ".." in path.split("/") or "\\" in path:
        return "o caminho precisa ficar dentro do repositório"
    if _TESTS.search(path) or path == case.test_path:
        return "é um teste, e a correção não pode mudar o que precisa funcionar"
    if _OFF_LIMITS.search(path):
        return "este arquivo não faz parte da correção"
    a, b = case.trees.get("A"), case.trees["B"]
    if a and a.prefix != b.prefix and a.prefix and path.startswith(a.prefix + "/"):
        return "é da versão A, que já está no ar; corrija a B"
    if path not in b.files and (case.root / path).exists():
        return "este arquivo é ignorado pelo git ou pode guardar segredos"
    return ""


def _broken(case: Case, path: str, old: str | None, new: str) -> str:
    try:
        if path.endswith(".py"):
            ast.parse(new)
        elif path.endswith(".json"):
            json.loads(new)
        elif path == case.config_path:
            return _config_change(yaml.safe_load(old or "") or {}, yaml.safe_load(new) or {})
        elif path.endswith((".yml", ".yaml")):
            list(yaml.safe_load_all(new))
    except (SyntaxError, ValueError, yaml.YAMLError) as error:
        return f"deixa de ser válido: {str(error).splitlines()[0]}"
    return ""


def _config_change(old: dict[str, Any], new: dict[str, Any]) -> str:
    """No releaselab.yml só pode mudar o que o deploy também muda: variáveis e como B é compilada e sobe."""

    def fixed(config: dict[str, Any]) -> dict[str, Any]:
        config = json.loads(json.dumps(config, default=str))
        (config.get("app") or {}).pop("env", None)
        versions = config.get("versions") or {}
        b = {k: v for k, v in (versions.pop("B", None) or {}).items() if k not in _CONFIG_KEYS}
        return {**config, "app": config.get("app") or {}, "versions": versions, "B": b}

    if fixed(old) != fixed(new):
        return "só app.env e build, start, static e env de versions.B podem mudar; cenários, política e a versão A não"
    return ""


def patch(case: Case, files: dict[str, str]) -> str:
    """Um patch para git apply, a partir da raiz do repositório."""
    tree = case.trees["B"]
    with tempfile.TemporaryDirectory(prefix="releaselab-") as tmp:
        folder = Path(tmp)
        for side in "ab":
            (folder / side).mkdir()
            for path, text in files.items():
                content = tree.raw(path) if side == "a" else text
                if content is not None:
                    target = folder / side / path
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(content.encode())
        out = git(folder, "diff", "--no-index", "--no-prefix", "--no-color", "--no-renames", "a", "b", ok=(0, 1))
        return out.decode()


def check_patch(case: Case, text: str) -> list[str]:
    changed = sum(row.startswith(("+", "-")) and not row.startswith(("+++", "---")) for row in text.splitlines())
    if changed > _MAX_LINES:
        return [f"a correção tem {changed} linhas alteradas; o limite é {_MAX_LINES}"]
    return []
