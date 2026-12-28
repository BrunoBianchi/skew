"""O agente como um grafo do LangGraph.

    recuperar → investigar ⇄ conferir → corrigir ⇄ conferir → aprovar → verificar
                                            ↑                              │
                                            └──────── o motor reprovou ────┘

O modelo investiga e propõe. Código confere, uma pessoa aprova a execução e o motor dá o veredito.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Literal, TypedDict

from langchain_core.embeddings import Embeddings
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AnyMessage, HumanMessage
from langgraph.graph import START, StateGraph
from langgraph.graph.state import CompiledStateGraph
from langgraph.runtime import Runtime
from langgraph.types import Checkpointer, interrupt

from . import check, knowledge, prompts
from .case import Case
from .model import NoConclusion, ask, chat_model, embeddings_model
from .schemas import NOT_SKEW, Diagnosis, Proposal
from .tools import case_tools
from .verify import verify, why_not

_ROUNDS = 2  # tentativas de cada etapa que a conferência automática pode devolver
_TRIALS = 2  # correções diferentes levadas ao motor


@dataclass
class Settings:
    """O que muda de uma instalação para outra."""

    model: BaseChatModel = field(default_factory=chat_model)
    embeddings: Embeddings | None = field(default_factory=embeddings_model)
    binary: str = "releaselab"


class Request(TypedDict, total=False):
    config: str  # caminho do releaselab.yml
    report: str  # pasta do relatório; vazio usa a padrão
    scenario: str  # vazio escolhe o primeiro que não passou
    code_a: str  # commits, quando as versões são imagens
    code_b: str
    propose: bool  # também propõe a correção
    verify: bool  # também roda o motor com ela, depois de uma pessoa aprovar


class State(Request, total=False):
    found: list[dict[str, Any]]  # trechos de código recuperados
    patterns: list[str]  # referências recuperadas
    investigation: list[AnyMessage]
    investigated: int
    diagnosis: dict[str, Any]
    repair: list[AnyMessage]
    repaired: int
    note: str
    files: dict[str, str]  # conteúdo novo de cada arquivo da correção
    patch: str
    problems: list[str]
    trials: int
    approved: bool
    verification: dict[str, Any]
    failure: str  # por que não houve conclusão


def _case(state: State) -> Case:
    names = ("config", "report", "scenario", "code_a", "code_b")
    return Case.load(*(str(state.get(name, "")) for name in names))


def retrieve(state: State, runtime: Runtime[Settings]) -> State:
    case, embeddings = _case(state), runtime.context.embeddings
    found = knowledge.snippets(case.trees, case.change, case.terms(), embeddings=embeddings)
    return {
        "patterns": knowledge.patterns(case.symptoms(), embeddings=embeddings),
        "found": [{"text": d.page_content, **{k: d.metadata[k] for k in ("version", "path", "line")}} for d in found],
    }


def investigate(state: State, runtime: Runtime[Settings]) -> State:
    case = _case(state)
    messages = list(state.get("investigation", []))
    if messages:
        messages.append(HumanMessage(prompts.problems(state["problems"])))
    else:
        messages.append(HumanMessage(prompts.investigation(case, state["found"], state["patterns"])))
    try:
        answer, messages = ask(runtime.context.model, prompts.investigator(), messages, case_tools(case), Diagnosis)
    except NoConclusion as error:
        # Se a primeira resposta só tinha citações erradas, ela ainda vale, com menos confiança.
        return {"investigated": _ROUNDS} if state.get("diagnosis") else {"failure": str(error)}
    return {
        "diagnosis": answer.model_dump(),
        "investigation": messages,
        "investigated": state.get("investigated", 0) + 1,
    }


def review(state: State) -> State:
    trees = _case(state).trees
    diagnosis = Diagnosis(**state["diagnosis"])
    problems = check.check_diagnosis(trees, diagnosis)
    if problems and state["investigated"] < _ROUNDS:
        return {"problems": problems}
    return {"problems": [], "diagnosis": check.settle(trees, diagnosis).model_dump()}


def propose(state: State, runtime: Runtime[Settings]) -> State:
    case = _case(state)
    messages = list(state.get("repair", []))
    trial = state.get("verification")
    if trial:
        messages.append(HumanMessage(prompts.rejected(trial["verdict"], trial["details"])))
    elif messages:
        messages.append(HumanMessage(prompts.problems(state["problems"])))
    else:
        messages.append(HumanMessage(prompts.repair(case, Diagnosis(**state["diagnosis"]))))
    try:
        answer, messages = ask(runtime.context.model, prompts.fixer(), messages, case_tools(case), Proposal)
    except NoConclusion as error:
        return {"note": f"Sem correção: {error}.", "repair": messages, "problems": [], "patch": "", "files": {}}
    files, problems = check.apply(case, answer.edits)
    patch = check.patch(case, files) if files and not problems else ""
    problems += check.check_patch(case, patch)
    repaired = state.get("repaired", 0) + 1
    out: State = {"repair": messages, "repaired": repaired, "note": answer.note, "files": files, "patch": patch}
    out |= {"problems": problems, "approved": False}
    if trial:
        out["verification"] = {}
    if problems and repaired >= _ROUNDS + state.get("trials", 0):
        out |= {"problems": [], "patch": "", "files": {}}
        out["note"] = f"{answer.note}\nA correção proposta foi descartada: {'; '.join(problems)}."
    return out


def approve(state: State) -> State:
    """Rodar o motor executa código escrito por um modelo. Quem decide é uma pessoa."""
    if reason := why_not(_case(state)):
        return {"approved": False, "note": f"{state['note']}\nNão deu para verificar: {reason}."}
    return {"approved": bool(interrupt({"scenario": _case(state).scenario["id"], "patch": state["patch"]}))}


def trial(state: State, runtime: Runtime[Settings]) -> State:
    result = verify(_case(state), state["files"], runtime.context.binary)
    return {"verification": result, "trials": state.get("trials", 0) + 1}


def _after_investigation(state: State) -> Literal["review", "__end__"]:
    return "__end__" if state.get("failure") else "review"


def _after_review(state: State) -> Literal["investigate", "propose", "__end__"]:
    if state["problems"]:
        return "investigate"
    diagnosis = state["diagnosis"]
    known = diagnosis["pattern"] not in NOT_SKEW and diagnosis["confidence"] != "baixa"
    ready = state.get("propose", True) and known and "B" in _case(state).trees
    return "propose" if ready else "__end__"


def _after_proposal(state: State) -> Literal["propose", "approve", "__end__"]:
    if state["problems"]:
        return "propose"
    return "approve" if state["patch"] and state.get("verify") else "__end__"


def _after_approval(state: State) -> Literal["trial", "__end__"]:
    return "trial" if state["approved"] else "__end__"


def _after_trial(state: State) -> Literal["propose", "__end__"]:
    wrong = state["verification"]["verdict"] not in ("PASS", "ERROR")
    return "propose" if wrong and state["trials"] < _TRIALS else "__end__"


def build(checkpointer: Checkpointer = None) -> CompiledStateGraph[State, Settings, Request, State]:
    """Compila o grafo. Para usar verify fora de um grafo que já guarde estado, passe um checkpointer."""
    builder = StateGraph(State, Settings, input_schema=Request)
    builder.add_node(retrieve)
    builder.add_node(investigate)
    builder.add_node(review)
    builder.add_node(propose)
    builder.add_node(approve)
    builder.add_node(trial)
    builder.add_edge(START, "retrieve")
    builder.add_edge("retrieve", "investigate")
    builder.add_conditional_edges("investigate", _after_investigation)
    builder.add_conditional_edges("review", _after_review)
    builder.add_conditional_edges("propose", _after_proposal)
    builder.add_conditional_edges("approve", _after_approval)
    builder.add_conditional_edges("trial", _after_trial)
    return builder.compile(checkpointer, name="releaselab")
