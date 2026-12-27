"""Recuperação: a base de conhecimento sobre version skew e o código das duas versões.

A busca padrão é por palavras (BM25), roda sem rede e entende nomes de código. Com um modelo de embeddings, as duas
ordens são combinadas.
"""

from __future__ import annotations

import math
import re
import unicodedata
from collections import Counter
from functools import cache
from pathlib import Path
from typing import Any

from langchain_core.callbacks import CallbackManagerForRetrieverRun
from langchain_core.documents import Document
from langchain_core.embeddings import Embeddings
from langchain_core.retrievers import BaseRetriever
from langchain_core.vectorstores import InMemoryVectorStore
from langchain_text_splitters import Language, MarkdownHeaderTextSplitter, RecursiveCharacterTextSplitter
from pydantic import PrivateAttr

from .repo import Change, Tree

_STOP = set(
    re.findall(
        r"\w+",
        "a ao aos as até com como da das de do dos e em entre essa esse esta este foi já mais mas na nas no nos não o"
        " os ou para pela pelas pelo pelos por porque quando que quem se sem ser seu sua são só também tem um uma"
        " an and are at be by for from has in is it not of on or that the this to was were with",
    )
)
_WORD = re.compile(r"[a-z]+|[0-9]+")
_CAMEL = re.compile(r"(?<=[a-z0-9])(?=[A-Z][A-Za-z])|(?<=[A-Z])(?=[A-Z][a-z])")


def tokenize(text: str) -> list[str]:
    """Separa camelCase e snake_case e ignora acentos: totalDePedidos encontra pedidos."""
    text = "".join(c for c in unicodedata.normalize("NFKD", _CAMEL.sub(" ", text)) if not unicodedata.combining(c))
    return [w for w in _WORD.findall(text.lower()) if w not in _STOP and (len(w) > 1 or w.isdigit())]


class Search(BaseRetriever):
    """Um retriever do LangChain sobre documentos em memória."""

    docs: list[Document]
    k: int = 4
    embeddings: Embeddings | None = None

    _tokens: list[Counter[str]] = PrivateAttr(default_factory=list)
    _idf: dict[str, float] = PrivateAttr(default_factory=dict)
    _length: float = PrivateAttr(default=1.0)
    _vectors: InMemoryVectorStore | None = PrivateAttr(default=None)

    def model_post_init(self, context: Any, /) -> None:
        self._tokens = [Counter(tokenize(d.page_content)) for d in self.docs]
        seen = Counter(word for tokens in self._tokens for word in tokens)
        total = len(self.docs)
        self._idf = {w: math.log(1 + (total - n + 0.5) / (n + 0.5)) for w, n in seen.items()}
        self._length = sum(t.total() for t in self._tokens) / total if total else 1.0
        if self.embeddings and self.docs:
            self._vectors = InMemoryVectorStore(self.embeddings)
            self._vectors.add_documents(self.docs, ids=[str(i) for i in range(total)])

    def _by_words(self, query: str) -> list[int]:
        words = set(tokenize(query))
        scores = []
        for i, tokens in enumerate(self._tokens):
            norm = 1.2 * (0.25 + 0.75 * tokens.total() / self._length)
            score = sum(self._idf[w] * tokens[w] * 2.2 / (tokens[w] + norm) for w in words if w in tokens)
            if score > 0:
                scores.append((-score, i))
        return [i for _, i in sorted(scores)]

    def _by_meaning(self, query: str) -> list[int]:
        found = self._vectors.similarity_search(query, k=50) if self._vectors else []
        return [int(d.id or 0) for d in found]

    def _get_relevant_documents(self, query: str, *, run_manager: CallbackManagerForRetrieverRun) -> list[Document]:
        ranks: Counter[int] = Counter()
        for order in (self._by_words(query), self._by_meaning(query)):
            for place, i in enumerate(order[:50]):
                ranks[i] += 1 / (60 + place)  # type: ignore[assignment]
        return [self.docs[i] for i, _ in sorted(ranks.items(), key=lambda item: (-item[1], item[0]))[: self.k]]


def bundled(name: str) -> Path:
    """Arquivos que acompanham o pacote. Em um checkout, são os do plugin do Claude Code, duas pastas acima."""
    here = Path(__file__).parent
    return next(p for p in (here / name, here.parents[1] / name) if p.exists())


def references() -> dict[str, str]:
    """Os textos da skill version-skew, por nome: request, session, asset…"""
    return {p.stem: p.read_text("utf-8") for p in sorted((bundled("skills") / "version-skew/references").glob("*.md"))}


@cache
def _sections() -> tuple[Document, ...]:
    splitter = MarkdownHeaderTextSplitter([("#", "title"), ("##", "section")], strip_headers=False)
    out = []
    for name, text in references().items():
        for part in splitter.split_text(text):
            # O título diz do que a seção trata; sem ele, "Sinais" seria igual em todos os arquivos.
            title = part.metadata.get("title", "")
            body = part.page_content if title in part.page_content else f"# {title}\n{part.page_content}"
            out.append(Document(body, metadata={"name": name, **part.metadata}))
    return tuple(out)


def patterns(query: str, k: int = 3, embeddings: Embeddings | None = None) -> list[str]:
    """Os nomes das referências mais prováveis. A busca é por seção; quem lê recebe o arquivo inteiro."""
    search = Search(docs=list(_sections()), k=12, embeddings=embeddings)
    return list(dict.fromkeys(d.metadata["name"] for d in search.invoke(query)))[:k]


_LANGUAGES = {
    **dict.fromkeys(("js", "jsx", "mjs", "cjs", "vue", "svelte"), Language.JS),
    **dict.fromkeys(("ts", "tsx", "mts", "cts"), Language.TS),
    **{"py": Language.PYTHON, "go": Language.GO, "rb": Language.RUBY, "php": Language.PHP, "java": Language.JAVA},
    **{
        "kt": Language.KOTLIN,
        "cs": Language.CSHARP,
        "rs": Language.RUST,
        "ex": Language.ELIXIR,
        "md": Language.MARKDOWN,
    },
    **{"html": Language.HTML, "scala": Language.SCALA, "swift": Language.SWIFT},
}
_MAX_CANDIDATES = 200


def chunks(tree: Tree, path: str) -> list[Document]:
    """Um arquivo em trechos que respeitam a sintaxe, com a linha em que cada um começa."""
    text = tree.read(path)
    if not text:
        return []
    size: dict[str, Any] = {"chunk_size": 1400, "chunk_overlap": 0, "add_start_index": True}
    language = _LANGUAGES.get(path.rsplit(".", 1)[-1].lower())
    splitter = (
        RecursiveCharacterTextSplitter.from_language(language, **size)
        if language
        else RecursiveCharacterTextSplitter(**size)
    )
    out = splitter.create_documents([text], [{"version": tree.version, "path": path}])
    for doc in out:
        doc.metadata["line"] = text.count("\n", 0, doc.metadata["start_index"]) + 1
    return out


def snippets(
    trees: dict[str, Tree], change: Change | None, terms: list[str], k: int = 8, embeddings: Embeddings | None = None
) -> list[Document]:
    """Trechos de A e de B que citam os nomes do que falhou.

    O que mudou e o que fica na pasta da aplicação vem antes do resto do repositório, que pode ter outros projetos.
    """
    near: dict[tuple[str, str], Document] = {}
    far: dict[tuple[str, str], Document] = {}
    for tree in trees.values():
        changed = {pair["AB".index(tree.version)] for pair in change.files.values()} - {""} if change else set()
        votes: Counter[str] = Counter(changed)
        for term in terms:
            votes.update({hit.path for hit in tree.search(term, fixed=True, limit=400)})
        for path, _ in votes.most_common(_MAX_CANDIDATES):
            group = near if path in changed or not tree.prefix or path.startswith(tree.prefix + "/") else far
            for doc in chunks(tree, path):
                same = group.setdefault((path, doc.page_content), doc)
                if same is not doc:
                    same.metadata["version"] = "A e B"
    query = " ".join(terms)
    found: list[Document] = []
    for docs in (near, far):
        if docs and len(found) < k:
            found += Search(docs=list(docs.values()), k=k - len(found), embeddings=embeddings).invoke(query)
    return found
