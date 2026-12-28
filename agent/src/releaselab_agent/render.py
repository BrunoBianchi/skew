"""O diagnóstico em Markdown, para o terminal e para o comentário no pull request.

O texto foi escrito por um modelo que leu código e respostas de fora. Aqui ele perde o poder de mencionar pessoas, criar
links ou carregar imagens.
"""

from __future__ import annotations

import re
from typing import Any

from .case import Case
from .check import excerpt
from .knowledge import references
from .schemas import Diagnosis

_NAMES = {
    "regression": "a versão nova falha sozinha, sem relação com a troca",
    "test-problem": "o teste ou o ambiente não funcionou; a versão não foi testada",
    "other": "incompatibilidade entre as versões",
}


def plain(text: str) -> str:
    """O texto como texto: sem HTML, links, imagens, títulos nem ênfase."""
    text = re.sub(r"([\\<\[\]*`])", r"\\\1", text.strip())
    text = re.sub(r"(?<![^\W_])_|_(?![^\W_])|~(?=~)|(?m:^)\s*#", lambda m: m[0][:-1] + "\\" + m[0][-1], text)
    # O GitHub cria menções, referências e links a partir do texto pronto; um espaço invisível desfaz cada um.
    return re.sub(r"(?<=@)(?=\w)|(?<=#)(?=\d)|(?<=\bwww)(?=\.)|(?<=:)(?=//)", "\u200b", text)


def fence(text: str, language: str = "") -> str:
    ticks = "`" * max(3, max(map(len, re.findall(r"`+", text)), default=0) + 1)
    return f"{ticks}{language}\n{text.rstrip()}\n{ticks}"


def title(pattern: str) -> str:
    text = references().get(pattern, "")
    return text.split("\n", 1)[0].removeprefix("# ") if text else _NAMES.get(pattern, pattern)


def markdown(case: Case, state: dict[str, Any], usage: dict[str, Any]) -> str:
    scenario = case.scenario["id"]
    closing = "Escrito por um modelo de IA a partir do relatório. Não muda o veredito, que é do motor."
    if usage.get("model"):
        closing += f" Modelo: {usage['model']}."
    if state.get("failure") or not state.get("diagnosis"):
        reason = plain(state.get("failure", "sem resposta"))
        return (
            f"## {scenario}: sem explicação\n\nO agente não chegou a uma conclusão: {reason}.\n\n<sub>{closing}</sub>\n"
        )

    d = Diagnosis(**state["diagnosis"])
    confidence = d.confidence.replace("media", "média")
    out = [
        f"## Por que {scenario} terminou em {case.verdict}",
        f"**{plain(d.summary)}**",
        plain(d.explanation),
        f"Padrão: {plain(title(d.pattern))}. Confiança {confidence}.",
    ]
    if case.missing():
        out.append(plain(case.missing()))
    if d.citations:
        out.append("### Provas")
    for c in d.citations:
        line, text = excerpt(case.trees[c.version].read(c.path) or "", c.quote)
        label = case.report["versions"][c.version]["label"]
        out += [f"Versão {c.version} ({plain(label)}), `{c.path}`, linha {line}:", fence(text, _language(c.path))]
    out += ["### Correção", plain(d.fix)]
    patch, trial = state.get("patch"), state.get("verification") or {}
    if patch:
        out += [_trust(trial), fence(patch, "diff")]
        if case.config_path in state["files"]:
            out.append(f"Mexe no `{case.config_path}`: só vale se o deploy de verdade passar a fazer o mesmo.")
    if state.get("note"):
        out.append(plain(state["note"]))
    if d.rollout:
        out.append(f"**Publicação.** {plain(d.rollout)}")
    if d.unknowns:
        out.append(f"**Não confirmado.** {plain(d.unknowns)}")
    if case.others:
        out.append(f"Outros cenários que não passaram: {', '.join(case.others)}. Use `--scenario` para cada um.")
    return "\n\n".join([*out, f"<sub>{closing}</sub>"]) + "\n"


def _trust(trial: dict[str, Any]) -> str:
    if not trial:
        return "Proposta ainda não testada. Aplique e rode o cenário de novo antes de confiar nela:"
    if trial["verdict"] == "PASS":
        return "Testada: com ela aplicada em uma cópia do projeto, o motor respondeu **PASS**."
    if trial["verdict"] == "ERROR":
        return "Não deu para testar: o motor não terminou com ela aplicada."
    return f"**Não resolve.** Com ela aplicada, o motor ainda respondeu {trial['verdict']}. Fica como ponto de partida:"


def _language(path: str) -> str:
    suffix = path.rsplit(".", 1)[-1].lower() if "." in path.rsplit("/", 1)[-1] else ""
    return suffix if suffix.isalnum() else ""
