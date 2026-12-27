"""Ferramentas do agente. Todas só leem, e só o que o git conhece nas duas versões."""

from __future__ import annotations

from typing import Literal

from langchain_core.tools import BaseTool, tool

from .case import Case
from .knowledge import patterns, references
from .repo import AgentError, Tree

_MAX_LINES = 250
_MAX_DIFF = 300

Version = Literal["A", "B"]


def case_tools(case: Case) -> list[BaseTool]:
    def tree(version: str) -> Tree:
        if version not in case.trees:
            raise AgentError(case.missing())
        return case.trees[version]

    @tool
    def read_file(version: Version, path: str, start: int = 1, end: int = 0) -> str:
        """Lê um arquivo de uma versão, com o número de cada linha. Informe start e end para ler só uma parte;
        sem end, vão até 250 linhas."""
        try:
            code = tree(version)
        except AgentError as error:
            return str(error)
        found = code.find(path)
        text = code.read(found) if found else None
        if text is None:
            name = path.rsplit("/", 1)[-1]
            near = sorted(f for f in code.files if f.endswith("/" + name) or f == name)[:5]
            return f"{path} não existe na versão {version}." + (f" Parecidos: {', '.join(near)}." if near else "")
        lines = text.splitlines()
        first = min(max(start, 1), max(len(lines), 1))
        last = min(end if end >= first else len(lines), first + _MAX_LINES - 1, len(lines))
        body = "\n".join(f"{n}| {lines[n - 1]}" for n in range(first, last + 1))
        rest = f"\n(o arquivo tem {len(lines)} linhas)" if last < len(lines) or first > 1 else ""
        return f"{version}:{found}\n{body}{rest}"

    @tool
    def search_code(version: Version, pattern: str, glob: str = "") -> str:
        """Procura uma expressão regular no código de uma versão, sem diferenciar maiúsculas. glob limita os
        arquivos, como *.py ou src/api/*. Prefira termos específicos: um campo, uma rota, uma mensagem."""
        try:
            hits = tree(version).search(pattern, glob)
        except AgentError as error:
            return str(error)
        return "\n".join(f"{h.path}:{h.line}: {h.text.strip()[:200]}" for h in hits) or "Nada encontrado."

    @tool
    def show_change(path: str = "") -> str:
        """Mostra o que muda de A para B. Sem path, lista os arquivos alterados; com path, a diferença de um deles."""
        if not case.change:
            return case.missing()
        if not path:
            return case.change.summary(200)
        for name, pair in case.change.files.items():
            if path.removeprefix("./") in (name, *pair):
                lines = case.change.diff(name).splitlines()
                rest = f"\n(mais {len(lines) - _MAX_DIFF} linhas; use read_file)" if len(lines) > _MAX_DIFF else ""
                return "\n".join(lines[:_MAX_DIFF]) + rest
        return f"{path} não muda entre as versões."

    @tool
    def search_knowledge(query: str) -> str:
        """Consulta a base sobre incompatibilidades entre versões: sinais, causas e correções de cada padrão. Descreva
        o sintoma ou o que você quer corrigir."""
        texts = references()
        return "\n\n".join(texts[name] for name in patterns(query, 2)) or "Nada encontrado."

    return [read_file, search_code, show_change, search_knowledge]
