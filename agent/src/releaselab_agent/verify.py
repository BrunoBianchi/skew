"""Só o motor diz se uma correção funciona: aplica em uma cópia do projeto e roda o cenário de novo."""

from __future__ import annotations

import os
import re
import shutil
import signal
import subprocess
import tempfile
from pathlib import Path
from typing import Any

from .case import Case
from .repo import AgentError, NothingFailed, git

_LIMIT = 20 * 60  # segundos
# A correção foi escrita por um modelo. Ela roda sem as credenciais de quem chamou, e o resultado de um experimento
# não vai para o servidor do ReleaseLab.
_KEEP_OUT = re.compile(
    r"^(ANTHROPIC|OPENAI|GOOGLE|AZURE|AWS|LANGSMITH|LANGCHAIN|CLAUDE|RELEASELAB_SERVER|RELEASELAB_AGENT)_"
    r"|(_API_KEY|_TOKEN|_SECRET|_PASSWORD)$"
)
# Pastas e arquivos que o git ignora, mas sem os quais a aplicação não compila nem sobe.
_NEEDED = re.compile(r"(^|/)(node_modules|\.venv|venv|vendor|\.env[^/]*)$")


def why_not(case: Case) -> str:
    """O motivo de não dar para verificar, se houver."""
    source = case.report["versions"]["B"]["source"]
    if source in ("image", "url"):
        return "a versão B é uma imagem ou um endereço: construa outra com a correção e rode o teste"
    if "B" not in case.trees:
        return case.missing()
    return ""


def command(case: Case, binary: str, config: Path, out: Path, candidate: str = "") -> list[str]:
    args = [binary, "run", "-c", str(config), "--scenario", case.scenario["id"], "--out", str(out)]
    a = case.report["versions"]["A"]
    if a["source"] == "git":
        args += ["--a", a["id"]]
    elif a["source"] == "image":
        args += ["--image-a", a.get("pinned") or a["ref"]]
    return args + (["--b", candidate] if candidate else [])


def verify(case: Case, files: dict[str, str], binary: str) -> dict[str, Any]:
    """O veredito do motor com a correção aplicada. A pasta de trabalho não é tocada."""
    tmp = Path(tempfile.mkdtemp(prefix="releaselab-agente-"))
    try:
        copy = _copy(case, tmp / "projeto")
        for path, text in files.items():
            target = copy / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(text.encode())
        candidate = _commit(copy) if case.report["versions"]["B"]["source"] == "git" else ""
        out = tmp / "relatorio"
        done = _run(command(case, binary, copy / case.config_path, out, candidate), copy)
        try:
            again = Case.load(str(copy / case.config_path), str(out), case.scenario["id"])
        except NothingFailed:
            return {"verdict": "PASS", "details": ""}
        except AgentError as error:
            return {"verdict": "ERROR", "details": f"{error}\n{done[-3000:]}"}
        return {"verdict": again.verdict, "details": f"{again.scenario['reason']}\n\n{again.describe()}"[:20_000]}
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def _copy(case: Case, target: Path) -> Path:
    """Um clone que aproveita os objetos do original, com as alterações ainda não commitadas."""
    tree = case.trees["B"]
    git(case.root, "clone", "--quiet", "--shared", "--no-checkout", str(case.root), str(target))
    if tree.commit:
        git(target, "checkout", "--quiet", "--detach", tree.commit)
    else:
        git(target, "reset", "--quiet")
        listed = git(case.root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").split(b"\0")[:-1]
        for path in (os.fsdecode(raw) for raw in listed):
            source = case.root / path
            if source.is_file() or source.is_symlink():
                (target / path).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(source, target / path, follow_symlinks=False)
    ignored = git(case.root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
    for raw in ignored.split(b"\0")[:-1]:
        path = os.fsdecode(raw).rstrip("/")
        link = target / path
        if _NEEDED.search(path) and link.parent.is_dir() and not link.exists():
            link.symlink_to(case.root / path)
    return target


def _commit(copy: Path) -> str:
    git(copy, "add", "--all")
    who = ("-c", "user.name=releaselab-agent", "-c", "user.email=agente@localhost", "-c", "commit.gpgsign=false")
    git(copy, *who, "commit", "--quiet", "--no-verify", "-m", "correção em teste")
    return git(copy, "rev-parse", "HEAD").decode().strip()


def _run(args: list[str], cwd: Path) -> str:
    env = {k: v for k, v in os.environ.items() if not _KEEP_OUT.search(k)}
    try:
        process = subprocess.Popen(
            args, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True
        )
    except FileNotFoundError:
        raise AgentError(f"não encontrei o comando {args[0]}; instale o ReleaseLab ou defina RELEASELAB_BIN") from None
    try:
        out, _ = process.communicate(timeout=_LIMIT)
    except subprocess.TimeoutExpired:
        # SIGINT deixa o motor derrubar os servidores e containers que subiu.
        os.killpg(process.pid, signal.SIGINT)
        out, _ = process.communicate(timeout=60)
    return out.decode(errors="replace")
