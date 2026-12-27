"""O que o modelo devolve. Só listas e objetos planos: todos os provedores aceitam."""

from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, Field

# Um nome por arquivo em skills/version-skew/references, mais os três casos em que não há incompatibilidade.
Pattern = Literal[
    "request",
    "response",
    "route",
    "asset",
    "session",
    "csrf",
    "client-state",
    "service-worker",
    "navigation",
    "realtime",
    "data",
    "duplicate",
    "regression",
    "test-problem",
    "other",
]
NOT_SKEW = ("regression", "test-problem")


class Citation(BaseModel):
    """Um trecho que prova o que foi dito."""

    version: Literal["A", "B"]
    path: str = Field(description="Caminho do arquivo a partir da raiz do repositório.")
    quote: str = Field(description="Trecho contínuo copiado do arquivo, de uma a cinco linhas, sem reticências.")


class Diagnosis(BaseModel):
    """A causa de uma falha de transição e as provas dela."""

    pattern: Pattern = Field(
        description="O padrão reconhecido. regression: B falha sozinha. test-problem: o teste ou o ambiente não "
        "funcionou. other: há incompatibilidade, mas nenhum padrão descreve."
    )
    summary: str = Field(description="A causa em uma frase, com os nomes que aparecem no código.")
    explanation: str = Field(description="Como o que A faz encontra o que B não aceita. De duas a quatro frases.")
    confidence: Literal["alta", "media", "baixa"]
    citations: list[Citation]
    fix: str = Field(description="Onde e como corrigir, em até três frases.")
    rollout: str = Field(description="Até quando a compatibilidade fica e o que muda na publicação.")
    unknowns: str = Field(description="O que não foi possível confirmar. Vazio se nada.")


class Edit(BaseModel):
    """Uma troca de texto em um arquivo da versão B."""

    path: str = Field(description="Caminho do arquivo a partir da raiz do repositório.")
    old: str = Field(
        description="Trecho exato, com espaços e quebras de linha, que aparece uma única vez. Vazio cria o arquivo."
    )
    new: str = Field(description="O texto que fica no lugar.")


class Proposal(BaseModel):
    """A menor mudança que faz as duas versões conviverem."""

    edits: list[Edit] = Field(description="Vazio quando não há correção segura.")
    note: str = Field(description="O que muda a decisão de aplicar, ou por que não há correção segura. Pode ser vazio.")
