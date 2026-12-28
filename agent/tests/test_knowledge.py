from __future__ import annotations

import json
from pathlib import Path
from typing import get_args

import pytest
from langchain_core.documents import Document
from langchain_core.embeddings import Embeddings

from conftest import Project
from releaselab_agent import knowledge
from releaselab_agent.case import Case
from releaselab_agent.schemas import NOT_SKEW, Pattern

ROWS = [json.loads(row) for row in (Path(__file__).parent / "retrieval.jsonl").read_text("utf-8").splitlines()]


def hits(k: int) -> float:
    return sum(row["want"] in knowledge.patterns(row["query"], k) for row in ROWS) / len(ROWS)


def test_finds_the_right_pattern() -> None:
    """Sintomas escritos à parte dos textos. Se cair, foi a base ou a busca que piorou."""
    assert hits(1) >= 0.85
    assert hits(3) >= 0.95


def test_every_pattern_has_a_reference_and_a_question() -> None:
    known = set(get_args(Pattern)) - {*NOT_SKEW, "other"}
    guides = {"not-skew", "rollout"}  # não são padrões
    assert known == set(knowledge.references()) - guides
    assert known <= {row["want"] for row in ROWS}


@pytest.mark.parametrize(
    ("text", "words"),
    [
        ("totalDePedidos", ["total", "pedidos"]),
        ("shipping_method", ["shipping", "method"]),
        ("HTTPServer sessão", ["http", "server", "sessao"]),
        ("NaN 404", ["nan", "404"]),
    ],
)
def test_tokenize(text: str, words: list[str]) -> None:
    assert knowledge.tokenize(text) == words


def test_code_that_mentions_the_failure_comes_first(project: Project) -> None:
    case = Case.load(project.config)
    found = knowledge.snippets(case.trees, case.change, case.terms())
    first = {(d.metadata["version"], d.metadata["path"]) for d in found[:2]}
    assert first == {("A", "server.js"), ("B", "server.js")}
    assert all(d.metadata["line"] >= 1 for d in found)


def test_the_same_snippet_appears_once(project: Project) -> None:
    case = Case.load(project.config)
    found = knowledge.snippets(case.trees, case.change, ["Loja"])
    assert [d.metadata["version"] for d in found if d.metadata["path"] == "README.md"] == ["A e B"]


def test_embeddings_add_what_words_miss() -> None:
    pytest.importorskip("numpy", reason="precisa do extra embeddings")

    class Meaning(Embeddings):
        def embed_documents(self, texts: list[str]) -> list[list[float]]:
            return [self.embed_query(t) for t in texts]

        def embed_query(self, text: str) -> list[float]:
            return [1.0, 0.0] if "login" in text or "entrar" in text else [0.0, 1.0]

    docs = [Document("tela para entrar"), Document("lista de pedidos")]
    assert knowledge.Search(docs=docs).invoke("login") == []
    assert knowledge.Search(docs=docs, embeddings=Meaning(), k=1).invoke("login") == [docs[0]]
