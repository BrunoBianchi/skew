"""Explica por que um teste de transição do ReleaseLab falhou e propõe a correção.

    from releaselab_agent import diagnose

    result = diagnose("releaselab.yml")
    print(result.markdown)

`build()` devolve o grafo do LangGraph, para usar como parte de outro, e `diagnose_release` é uma ferramenta do
LangChain, para um agente supervisor.
"""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
from functools import cached_property
from typing import Any

from langchain_core.tools import tool
from langgraph.checkpoint.memory import InMemorySaver
from langgraph.types import Command

from .case import Case
from .graph import Request, Settings, State, build
from .model import chat_model, usage
from .render import markdown
from .repo import AgentError, NothingFailed
from .schemas import Diagnosis

__all__ = [
    "AgentError",
    "Diagnosis",
    "NothingFailed",
    "Request",
    "Result",
    "Settings",
    "State",
    "build",
    "chat_model",
    "diagnose",
    "diagnose_release",
]
__version__ = "0.1.0"


@dataclass(frozen=True)
class Result:
    """O que o agente concluiu sobre um cenário."""

    case: Case
    state: dict[str, Any]

    @property
    def diagnosis(self) -> Diagnosis | None:
        """None quando o modelo não chegou a uma conclusão; o motivo está em state["failure"]."""
        return Diagnosis(**self.state["diagnosis"]) if self.state.get("diagnosis") else None

    @property
    def patch(self) -> str:
        """Para `git apply`, a partir da raiz do repositório. Vazio se não há correção segura."""
        return str(self.state.get("patch", ""))

    @cached_property
    def usage(self) -> dict[str, Any]:
        return usage([*self.state.get("investigation", []), *self.state.get("repair", [])])

    @cached_property
    def markdown(self) -> str:
        return markdown(self.case, self.state, self.usage)

    def as_dict(self) -> dict[str, Any]:
        """Uma versão em JSON, sem a conversa com o modelo."""
        kept = ("diagnosis", "patch", "note", "verification", "failure")
        out = {"scenario": self.case.scenario["id"], "verdict": self.case.verdict, "usage": self.usage}
        return out | {k: self.state[k] for k in kept if self.state.get(k)}


def diagnose(
    config: str = "releaselab.yml",
    *,
    report: str = "",
    scenario: str = "",
    code_a: str = "",
    code_b: str = "",
    propose: bool = True,
    approve: Callable[[str], bool] | None = None,
    settings: Settings | None = None,
    progress: Callable[[str], None] = lambda step: None,
) -> Result:
    """Explica a falha de um cenário do último relatório.

    `approve` liga a verificação: recebe o patch e diz se o motor pode rodar com ele em uma cópia do projeto. `progress`
    recebe o nome de cada etapa do grafo quando ela começa.
    """
    case = Case.load(config, report, scenario, code_a, code_b)
    request: Request = {
        "config": str(case.config),
        "report": str(case.report_dir),
        "scenario": case.scenario["id"],
        "code_a": code_a,
        "code_b": code_b,
        "propose": propose,
        "verify": approve is not None,
    }
    settings = settings or Settings()
    graph = build(InMemorySaver())
    thread: Any = {"configurable": {"thread_id": "diagnose"}}
    step: Any = request
    while step:
        for event in graph.stream(step, thread, context=settings, stream_mode="tasks"):
            if isinstance(event, dict) and "input" in event:  # a etapa começou; o outro evento traz "result"
                progress(event["name"])
        pause = [i for task in graph.get_state(thread).tasks for i in task.interrupts]
        step = Command(resume=bool(approve and approve(pause[0].value["patch"]))) if pause else None
    return Result(case, dict(graph.get_state(thread).values))


@tool
def diagnose_release(config: str = "releaselab.yml", scenario: str = "") -> str:
    """Explica por que um teste de transição do ReleaseLab falhou: a causa, as provas no código das duas versões e uma
    proposta de correção em forma de patch. Só lê; não altera arquivos nem muda o veredito. config é o caminho do
    releaselab.yml; sem scenario, vale o primeiro que não passou."""
    try:
        return diagnose(config, scenario=scenario).markdown
    except AgentError as error:
        return str(error)
