"""A escolha do modelo e os cuidados com cada chamada."""

from __future__ import annotations

import os
from collections.abc import Callable
from typing import Any, TypeVar

from langchain.agents import create_agent
from langchain.agents.middleware import (
    AgentMiddleware,
    ModelCallLimitMiddleware,
    ModelRefusalMiddleware,
    ModelRequest,
    ModelResponse,
    ToolCallLimitMiddleware,
    wrap_model_call,
)
from langchain.agents.structured_output import ProviderStrategy, StructuredOutputValidationError
from langchain.chat_models import init_chat_model
from langchain.embeddings import init_embeddings
from langchain_anthropic import ChatAnthropic
from langchain_anthropic.middleware import AnthropicPromptCachingMiddleware
from langchain_core.embeddings import Embeddings
from langchain_core.exceptions import ModelRefusalError
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AIMessage, AnyMessage
from langchain_core.tools import BaseTool
from pydantic import BaseModel

DEFAULT = "anthropic:claude-opus-5-6"
_MAX_TOOLS = 24
# Estes modelos podem recusar um pedido por engano: código de sessão e de autenticação parece coisa de ataque. Com
# fallbacks, a própria API refaz a chamada em outro modelo.
_WITH_FALLBACK = ("claude-opus-5-6", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-6", "claude-sonnet-5-5")


class NoConclusion(Exception):
    """O modelo parou sem uma resposta que dê para usar."""


def chat_model(name: str = "", effort: str = "") -> BaseChatModel:
    """O modelo escolhido por quem usa: qualquer um que o LangChain conheça, como openai:… ou ollama:…."""
    name = name or os.environ.get("RELEASELAB_AGENT_MODEL") or DEFAULT
    effort = effort or os.environ.get("RELEASELAB_AGENT_EFFORT", "")
    options: dict[str, Any] = {}
    if name.startswith(("anthropic:", "claude-")):
        # O raciocínio conta em max_tokens. O esforço padrão varia por modelo, então é sempre explícito.
        options = {"max_tokens": 16_000, "timeout": 600, "effort": effort or "medium"}
        if name.removeprefix("anthropic:") in _WITH_FALLBACK:
            options |= {"betas": ["server-side-fallback-2026-07-01"], "model_kwargs": {"fallbacks": "default"}}
    elif effort:
        options = {"reasoning_effort": effort}
    model = init_chat_model(name, **options)
    assert isinstance(model, BaseChatModel)  # noqa: S101 - sem configurable_fields, é sempre um modelo
    return model


def embeddings_model(name: str = "") -> Embeddings | None:
    """Opcional: sem ele, a busca é só por palavras."""
    name = name or os.environ.get("RELEASELAB_AGENT_EMBEDDINGS", "")
    return init_embeddings(name) if name else None


def _stop_reason(message: Any) -> str:
    details = message.response_metadata
    return str(details.get("stop_reason") or details.get("finish_reason") or "")


@wrap_model_call
def _complete(
    request: ModelRequest[Any], handler: Callable[[ModelRequest[Any]], ModelResponse[Any]]
) -> ModelResponse[Any]:
    """Uma resposta interrompida não vale nada: nem o texto, nem as ferramentas que ela pede. Tenta mais uma vez."""
    for attempt in (1, 2):
        try:
            response = handler(request)
        except StructuredOutputValidationError as invalid:
            if attempt == 2 or _stop_reason(invalid.ai_message) == "refusal":
                raise
            continue
        reason = _stop_reason(response.result[-1])
        if reason not in ("schema_enforcement_failed", "max_tokens", "length"):
            return response
    raise NoConclusion(f"a resposta do modelo veio incompleta ({reason})")


T = TypeVar("T", bound=BaseModel)


def ask(
    model: BaseChatModel, system: str, messages: list[AnyMessage], tools: list[BaseTool], schema: type[T]
) -> tuple[T, list[AnyMessage]]:
    """Deixa o modelo usar as ferramentas até responder no formato pedido. Devolve a resposta e a conversa inteira,
    que só pode crescer: o raciocínio de cada resposta vale apenas na conversa em que nasceu."""
    middleware: list[AgentMiddleware[Any, Any, Any]] = [
        # No limite, as ferramentas param de responder e o modelo conclui com o que tem.
        ToolCallLimitMiddleware(run_limit=_MAX_TOOLS),
        ModelCallLimitMiddleware(run_limit=_MAX_TOOLS + 6),
        AnthropicPromptCachingMiddleware(unsupported_model_behavior="ignore"),
        ModelRefusalMiddleware(),
        _complete,
    ]
    agent: Any = create_agent(
        model,
        tools,
        system_prompt=system,
        middleware=middleware,
        response_format=ProviderStrategy(schema) if isinstance(model, ChatAnthropic) else schema,
        checkpointer=False,
    )
    try:
        out = agent.invoke({"messages": messages})
    except ModelRefusalError:
        raise NoConclusion("o modelo recusou o pedido") from None
    except StructuredOutputValidationError:
        raise NoConclusion("a resposta do modelo veio fora do formato pedido") from None
    answer = out.get("structured_response")
    if not isinstance(answer, schema):
        raise NoConclusion("o modelo chegou ao limite de chamadas sem concluir")
    return answer, out["messages"]


def usage(messages: list[AnyMessage]) -> dict[str, Any]:
    """Quanto a conversa custou, em tokens, e qual modelo respondeu."""
    replies = [m for m in messages if isinstance(m, AIMessage)]
    counts = [m.usage_metadata for m in replies if m.usage_metadata]
    names = [str(m.response_metadata.get("model_name") or m.response_metadata.get("model") or "") for m in replies]
    return {
        "model": next((n for n in reversed(names) if n), ""),
        "calls": len(replies),
        "input_tokens": sum(c["input_tokens"] for c in counts),
        "output_tokens": sum(c["output_tokens"] for c in counts),
    }
