"""Acesso somente leitura ao código das duas versões.

O que sai daqui vai para um modelo de IA. Por isso só aparece o que o git conhece e não ignora, arquivos que costumam
guardar segredos ficam de fora e credenciais reconhecíveis são trocadas antes.
"""

from __future__ import annotations

import difflib
import re
import subprocess
from dataclasses import dataclass
from fnmatch import fnmatch
from functools import cached_property
from pathlib import Path

MAX_FILE = 400_000
MASK = "[REMOVIDO]"

_SECRET_FILE = re.compile(
    r"(^|/)(\.env(?!\.(example|sample|template)$)(\.[^/]*)?|[^/]*\.(pem|key|p12|pfx|jks|keystore|kdbx|tfvars|tfstate)"
    r"|id_(rsa|dsa|ecdsa|ed25519)|credentials(\.json)?|\.(npmrc|pypirc|netrc)|secrets?\.(ya?ml|json|toml))$",
    re.IGNORECASE,
)
_NOISE_FILE = re.compile(
    r"(^|/)(package-lock\.json|npm-shrinkwrap\.json|pnpm-lock\.yaml|go\.sum|[^/]*\.lock)$|\.min\.(js|css)$|\.map$"
)
_CREDENTIAL = re.compile(
    r"-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----|(?<=://)[^\s/:@]+:[^\s/@]+(?=@)"
    r"|\b(?:sk-[\w-]{20,}|rl_[\w-]{30,}|gh[pousr]_[A-Za-z0-9]{30,}|github_pat_\w{40,}|glpat-[\w-]{16,}|AKIA[0-9A-Z]{16}"
    r"|xox[abprs]-[\w-]{10,}|eyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]{10,})",
    re.DOTALL,
)


class AgentError(Exception):
    """O que impede o diagnóstico, em uma frase para quem usa."""


class NothingFailed(AgentError):
    """O relatório não tem falha para explicar."""


def redact(text: str) -> str:
    """Troca credenciais reconhecíveis, sem mudar o número de linhas."""
    return _CREDENTIAL.sub(lambda m: MASK + "\n" * m[0].count("\n"), text)


def git(root: Path, *args: str, ok: tuple[int, ...] = (0,)) -> bytes:
    done = subprocess.run(["git", "-C", str(root), *args], capture_output=True, timeout=60, check=False)
    if done.returncode not in ok:
        raise AgentError(f"git {args[0]}: {done.stderr.decode(errors='replace').strip()[:300]}")
    return done.stdout


def _under(path: str, folder: str) -> bool:
    return not folder or path.startswith(folder + "/")


@dataclass(frozen=True)
class Hit:
    path: str
    line: int
    text: str


@dataclass(frozen=True)
class Tree:
    """O código de uma versão: um commit ou, sem commit, a pasta de trabalho. Os caminhos partem da raiz do git."""

    version: str
    root: Path
    commit: str = ""
    prefix: str = ""  # pasta da aplicação
    hidden: str = ""  # pasta da outra versão, quando as duas moram lado a lado

    @cached_property
    def files(self) -> frozenset[str]:
        if self.commit:
            found = set()
            for entry in git(self.root, "ls-tree", "-r", "-z", "--long", self.commit).split(b"\0")[:-1]:
                meta, path = entry.split(b"\t", 1)
                mode, kind, _, size = meta.split()
                # Links simbólicos ficam de fora: podem apontar para fora do repositório.
                if kind == b"blob" and mode != b"120000" and int(size) <= MAX_FILE:
                    found.add(path.decode(errors="replace"))
        else:
            listed = git(self.root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").split(b"\0")[:-1]
            found = {p for p in (raw.decode(errors="replace") for raw in listed) if self._readable(p)}
        return frozenset(p for p in found if self._visible(p))

    def _readable(self, path: str) -> bool:
        file = self.root / path
        inside = file.resolve().is_relative_to(self.root.resolve())
        return inside and file.is_file() and not file.is_symlink() and file.stat().st_size <= MAX_FILE

    def _visible(self, path: str) -> bool:
        if _SECRET_FILE.search(path) or _NOISE_FILE.search(path):
            return False
        return self.hidden == self.prefix or not _under(path, self.hidden) or _under(path, self.prefix)

    def find(self, path: str) -> str:
        """Aceita o caminho a partir da raiz do git ou da pasta da aplicação."""
        path = path.strip().removeprefix("./")
        for candidate in (path, f"{self.prefix}/{path}"):
            if candidate in self.files:
                return candidate
        return ""

    def raw(self, path: str) -> str | None:
        """O texto exato do arquivo, só para montar uma correção. None quando ele não existe ou é binário."""
        if path not in self.files:
            return None
        data = git(self.root, "cat-file", "blob", f"{self.commit}:{path}") if self.commit else self._bytes(path)
        return None if b"\0" in data[:8000] else data.decode(errors="replace")

    def _bytes(self, path: str) -> bytes:
        return (self.root / path).read_bytes()

    def read(self, path: str) -> str | None:
        text = self.raw(path)
        return None if text is None else redact(text)

    def search(self, pattern: str, glob: str = "", *, fixed: bool = False, limit: int = 60) -> list[Hit]:
        args = ["grep", "-n", "-I", "-i", "--null", "--no-color", "-F" if fixed else "-E", "-e", pattern]
        # Sem commit, --untracked inclui os arquivos novos e continua ignorando os que o git ignora.
        out = git(self.root, *args, *([self.commit] if self.commit else ["--untracked"]), ok=(0, 1))
        hits = []
        for row in out.decode(errors="replace").split("\n"):
            parts = row.split("\0", 2)
            if len(parts) != 3:
                continue
            path = parts[0].removeprefix(f"{self.commit}:") if self.commit else parts[0]
            if path in self.files and (not glob or fnmatch(path, glob) or fnmatch(path.rsplit("/", 1)[-1], glob)):
                hits.append(Hit(path, int(parts[1]), redact(parts[2])))
                if len(hits) == limit:
                    break
        return hits


class Change:
    """O que muda de A para B, arquivo por arquivo."""

    def __init__(self, a: Tree, b: Tree) -> None:
        self.a, self.b = a, b
        self._side_by_side = a.prefix != b.prefix

    def _pairs(self, tree: Tree) -> dict[str, str]:
        if not self._side_by_side:
            return {p: p for p in tree.files}
        # Com as versões em pastas diferentes, v1/server.js corresponde a v2/server.js.
        return {p[len(tree.prefix) + 1 if tree.prefix else 0 :]: p for p in tree.files if _under(p, tree.prefix)}

    @cached_property
    def files(self) -> dict[str, tuple[str, str]]:
        """Arquivo alterado: o caminho dele em A e em B, vazio no lado em que não existe."""
        old, new = self._pairs(self.a), self._pairs(self.b)
        names = old.keys() | new.keys()
        if self._side_by_side:
            names = {n for n in names if not (n in old and n in new) or self.a.raw(old[n]) != self.b.raw(new[n])}
        elif self.a.commit == self.b.commit:
            return {}
        else:
            names &= self._touched()
        return {n: (old.get(n, ""), new.get(n, "")) for n in sorted(names)}

    def _touched(self) -> set[str]:
        """Os candidatos, sem ler o repositório inteiro."""
        ends = [t.commit for t in (self.a, self.b) if t.commit]
        out = git(self.a.root, "diff", "--name-only", "--no-renames", "-z", *ends, "--")
        if len(ends) < 2:
            out += git(self.a.root, "ls-files", "-z", "--others", "--exclude-standard")
        return {p.decode(errors="replace") for p in out.split(b"\0")[:-1]}

    def diff(self, name: str) -> str:
        x, y = self.files[name]
        old, new = (self.a.read(x) if x else ""), (self.b.read(y) if y else "")
        if old is None or new is None:
            return f"{name}: arquivo binário\n"
        names = (f"A/{x}" if x else "/dev/null", f"B/{y}" if y else "/dev/null")
        return "\n".join(difflib.unified_diff(old.splitlines(), new.splitlines(), *names, lineterm="")) + "\n"

    def summary(self, limit: int = 60) -> str:
        if not self.files:
            return "O código das duas versões é o mesmo. O que muda está em como cada uma é compilada ou sobe."
        rows = []
        for name in list(self.files)[:limit]:
            body = self.diff(name).splitlines()[2:]
            plus, minus = (sum(row.startswith(sign) for row in body) for sign in "+-")
            rows.append(f"{name}  +{plus} -{minus}")
        if len(self.files) > limit:
            rows.append(f"… e mais {len(self.files) - limit} arquivos")
        return "\n".join(rows)
