"""O caso a investigar: o que o relatório do motor registrou sobre um cenário que não passou."""

from __future__ import annotations

import json
import re
from collections.abc import Iterator
from dataclasses import dataclass
from functools import cached_property
from pathlib import Path
from typing import Any

import yaml

from .repo import AgentError, Change, NothingFailed, Tree, git, redact

TRANSITION = "A-B"
_MAX_EVENTS = 50
_MAX_BODY = 400
_MAX_LOG = 3000


@dataclass(frozen=True)
class Case:
    config: Path
    report_dir: Path
    report: dict[str, Any]
    scenario: dict[str, Any]
    transition: str  # a execução que explica o veredito
    run: dict[str, Any]
    code_a: str = ""  # commit de A ou de B, quando o relatório não diz: imagens e endereços
    code_b: str = ""

    @classmethod
    def load(cls, config: str, report: str = "", scenario: str = "", code_a: str = "", code_b: str = "") -> Case:
        file = Path(config).resolve()
        if not file.is_file():
            raise AgentError(f"não encontrei {config}")
        folder = Path(report).resolve() if report else file.parent / ".releaselab" / "report"
        try:
            data = json.loads((folder / "report.json").read_text("utf-8"))
        except FileNotFoundError:
            raise AgentError(f"não há relatório em {folder}; rode releaselab run antes") from None
        except ValueError as error:
            raise AgentError(f"o relatório em {folder} não é um JSON válido: {error}") from None
        if data.get("schemaVersion") != 1:
            raise AgentError(f"esta versão do agente não lê relatórios no formato {data.get('schemaVersion')}")
        chosen = _choose(data, scenario)
        transition, run = _failure(chosen)
        return cls(file, folder, data, chosen, transition, run, code_a, code_b)

    @property
    def verdict(self) -> str:
        return str(self.scenario["verdict"])

    @property
    def others(self) -> list[str]:
        """Outros cenários que também não passaram."""
        return [s["id"] for s in self.report["scenarios"] if s["verdict"] != "PASS" and s["id"] != self.scenario["id"]]

    @cached_property
    def root(self) -> Path:
        try:
            return Path(git(self.config.parent, "rev-parse", "--show-toplevel").decode().strip()).resolve()
        except AgentError:
            raise AgentError(f"{self.config.parent} não está em um repositório git") from None

    @cached_property
    def settings(self) -> dict[str, Any]:
        return yaml.safe_load(self.config.read_text("utf-8")) or {}

    @cached_property
    def config_path(self) -> str:
        return self.config.relative_to(self.root).as_posix()

    @cached_property
    def test_path(self) -> str:
        """O arquivo do teste a partir da raiz do git, ou vazio se ele estiver fora do repositório."""
        folder = self.config.parent / (self.settings.get("playwright") or {}).get("dir", ".")
        file = (folder / self.scenario["test"].split("::")[0]).resolve()
        return file.relative_to(self.root).as_posix() if file.is_relative_to(self.root) else ""

    @cached_property
    def trees(self) -> dict[str, Tree]:
        """O código das versões que dá para ler. Falta a que é uma imagem ou um endereço sem commit conhecido."""
        found = {}
        for name, override in (("A", self.code_a), ("B", self.code_b)):
            version = self.report["versions"][name]
            commit = override or (version.get("id", "") if version["source"] == "git" else "")
            if commit:
                try:
                    out = git(self.root, "rev-parse", "--verify", "--quiet", "--end-of-options", commit + "^{commit}")
                except AgentError:
                    continue
                found[name] = Tree(name, self.root, out.decode().strip(), self._folder(name))
            elif version["source"] == "path" or name == "B":
                # Quando B é uma imagem, o código ao lado do relatório é o melhor palpite.
                found[name] = Tree(name, self.root, "", self._folder(name))
        if len(found) == 2 and found["A"].commit == found["B"].commit:
            a, b = found["A"], found["B"]
            found = {
                "A": Tree("A", a.root, a.commit, a.prefix, hidden=b.prefix),
                "B": Tree("B", b.root, b.commit, b.prefix, hidden=a.prefix),
            }
        return found

    def _folder(self, name: str) -> str:
        version = (self.settings.get("versions") or {}).get(name) or {}
        path = version.get("path") or (self.settings.get("app") or {}).get("path") or "."
        folder = (self.config.parent / path).resolve()
        if not folder.is_relative_to(self.root) or folder == self.root:
            return ""
        return folder.relative_to(self.root).as_posix()

    @cached_property
    def change(self) -> Change | None:
        return Change(self.trees["A"], self.trees["B"]) if len(self.trees) == 2 else None

    def missing(self) -> str:
        """O que o agente não consegue ver, para ninguém confiar demais na resposta."""
        lost = [n for n in "AB" if n not in self.trees]
        if not lost:
            return ""
        flags = " e ".join(f"--code-{n.lower()}" for n in lost)
        names = " e ".join(lost)
        return f"O código da versão {names} não está disponível neste repositório. Informe o commit com {flags}."

    # Consultas para a recuperação.

    def error(self) -> str:
        return redact(self.run.get("error", ""))

    def anomalies(self) -> list[dict[str, Any]]:
        return [e for e in self.run["timeline"] if e.get("anomaly")]

    def symptoms(self) -> str:
        """O que se vê, para procurar o padrão na base de conhecimento."""
        parts = [self.scenario["reason"], self.error()[:600]]
        for event in self.anomalies()[:6]:
            path = re.sub(r"\d+", " ", event.get("path", ""))
            parts += [event.get("method", ""), path, str(event.get("status", "")), event.get("resource", "")]
            parts += [event["anomaly"], event.get("responseBody", "")]
            # O navegador repete no console toda resposta de erro, seja qual for a causa.
            if not event.get("message", "").startswith("Failed to load resource"):
                parts.append(event.get("message", ""))
        return " ".join(parts)

    def terms(self) -> list[str]:
        """Nomes que devem aparecer no código: partes do endereço, campos e mensagens."""
        found: dict[str, None] = {}
        for event in self.anomalies()[:4]:
            path = event.get("path", "")
            if len(path) > 1:
                found[path] = None
            for part in path.split("/"):
                # relatorios-BFOQR6uh.js vem de um módulo chamado relatorios
                name = re.sub(r"([-._][\w-]{6,})?\.\w{1,5}$", "", part)
                if len(name) > 2 and not name.isdigit():
                    found[name] = None
            for body in (event.get("requestBody", ""), event.get("responseBody", "")):
                for text in _strings(body):
                    found[text] = None
        return list(found)[:20]

    # Texto para o modelo.

    def describe(self) -> str:
        """Tudo o que o relatório diz sobre a falha. É dado de fora: quem chama deve apresentá-lo como tal."""
        parts = [
            f"cenário: {self.scenario['id']}   teste: {self.scenario['test']}",
            f"execução descrita: {self.transition} #{self.run['index']}",
            *(f"versão {n}: {_version(self.report['versions'][n])}" for n in "AB"),
        ]
        if self.error():
            parts += ["", "## Erro do teste", self.error()[:2500]]
        parts += ["", "## Linha do tempo", *_lines(self.run["timeline"])]
        if self.transition == TRANSITION:
            parts += ["", "## Depois do mesmo ponto, sem trocar de versão"]
            for cell in self.scenario["cells"]:
                if cell["transition"] != TRANSITION and cell["runs"]:
                    after = [e for e in cell["runs"][0]["timeline"] if e.get("afterSwitch")]
                    parts += [f"{cell['transition']} ({cell['runs'][0]['status']}):", *(_lines(after) or ["(nada)"])]
        for name, tail in self._logs():
            parts += ["", f"## Fim de {name}", tail]
        parts += ["", f"## {self.config_path}", self.file_text(self.config)[:6000]]
        if self.test_path:
            parts += ["", f"## {self.test_path}", self.file_text(self.root / self.test_path)[:6000]]
        return "\n".join(parts)

    def _logs(self) -> Iterator[tuple[str, str]]:
        for item in self.run.get("evidence") or []:
            file = (self.report_dir / item["path"]).resolve()
            if item["name"] == "playwright.log" and self.error():
                continue  # só repete o erro do teste
            if item["kind"] == "log" and file.is_relative_to(self.report_dir) and file.is_file():
                tail = file.read_bytes()[-_MAX_LOG:].decode(errors="ignore").strip()
                if tail:
                    yield item["name"], redact(tail)

    @staticmethod
    def file_text(file: Path) -> str:
        return redact(file.read_text("utf-8", errors="replace")) if file.is_file() else "(não encontrado)"


def _choose(report: dict[str, Any], scenario: str) -> dict[str, Any]:
    if scenario:
        for s in report["scenarios"]:
            if s["id"] == scenario:
                if s["verdict"] == "PASS":
                    raise NothingFailed(f"o cenário {scenario} passou: não há falha para explicar")
                return s
        raise AgentError(f"o cenário {scenario} não está no relatório")
    failed = [s for s in report["scenarios"] if s["verdict"] != "PASS"]
    if not failed:
        raise NothingFailed("todos os cenários passaram: não há falha para explicar")
    return next((s for s in failed if s["critical"]), failed[0])


def _failure(scenario: dict[str, Any]) -> tuple[str, dict[str, Any]]:
    """A mesma escolha do motor: um controle que falha explica mais do que a troca."""
    divergence = scenario.get("divergence")
    for transition in ("B-B", "A-A", TRANSITION):
        for cell in scenario["cells"]:
            if cell["transition"] != transition:
                continue
            for run in cell["runs"]:
                if run["status"] == "PASS":
                    continue
                if transition != TRANSITION or not divergence or divergence["run"] == run["index"]:
                    return transition, run
    raise AgentError(f"o relatório não diz qual execução de {scenario['id']} falhou")


def _version(version: dict[str, Any]) -> str:
    origin = {"git": "git", "path": "pasta", "image": "imagem", "url": "endereço"}[version["source"]]
    commit = f", {version['id'][:19]}" if version.get("id") else ""
    return f"{version['label']} ({origin} {version['ref']}{commit})"


def _lines(events: list[dict[str, Any]]) -> list[str]:
    """O que vem depois da troca interessa mais do que o carregamento da página."""
    skip = 0
    if len(events) > _MAX_EVENTS:
        switch = next((i for i, e in enumerate(events) if e["kind"] == "switch"), 0)
        skip = min(len(events) - _MAX_EVENTS, max(0, switch - _MAX_EVENTS // 4))
    out = [f"(os primeiros {skip} eventos ficaram de fora)"] if skip else []
    out += [f"{e['offsetMs'] / 1000:.2f}s {_line(e)}" for e in events[skip : skip + _MAX_EVENTS]]
    if len(events) > skip + _MAX_EVENTS:
        out.append("(o restante está no relatório)")
    return out


def _line(event: dict[str, Any]) -> str:
    if event["kind"] != "request":
        return ": ".join(filter(None, (event.get("anomaly", ""), redact(event.get("message", ""))[:_MAX_BODY])))
    asked = f"{event.get('method', '')} {event.get('path', '')}"
    text = f"[{event.get('version', '')}] {asked} → HTTP {event.get('status', '?')}"
    if event.get("resource") in ("document", "script", "style"):
        text += f" ({event['resource']}, {event.get('contentType', '')})"
    for label, key in (("enviado", "requestBody"), ("recebido", "responseBody")):
        if event.get(key):
            text += f" | {label}: {redact(event[key])[:_MAX_BODY]}"
    return text


def _strings(body: str) -> Iterator[str]:
    """Chaves e textos curtos de um corpo JSON."""
    try:
        value = json.loads(body)
    except ValueError:
        return
    queue = [value]
    while queue:
        item = queue.pop(0)
        if isinstance(item, dict):
            yield from (k for k in item if len(k) > 2)
            queue += item.values()
        elif isinstance(item, list):
            queue += item[:3]
        elif isinstance(item, str) and 3 < len(item) <= 80 and not item.startswith("["):
            yield item
