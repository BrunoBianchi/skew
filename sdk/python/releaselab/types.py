"""Tipos do relatório e da API do servidor. As chaves são as do JSON.

Gerado por sdk/types_test.go a partir dos tipos em Go. Para atualizar: UPDATE=1 go test ./sdk
"""

from __future__ import annotations

from typing import TYPE_CHECKING, Dict, List, Literal, TypedDict

if TYPE_CHECKING:
    from typing_extensions import NotRequired

#: Verdict é o resultado de uma execução, célula ou cenário.
Verdict = Literal["PASS", "FAIL", "TRANSITION_REGRESSION", "INCONCLUSIVE", "FLAKY"]


class Event(TypedDict):
    """Event é um fato observado. Todos os textos já chegam mascarados."""

    offsetMs: int
    kind: str
    afterSwitch: bool
    version: NotRequired[str]
    method: NotRequired[str]
    path: NotRequired[str]
    status: NotRequired[int]
    resource: NotRequired[str]
    contentType: NotRequired[str]
    durationMs: NotRequired[int]
    requestBody: NotRequired[str]
    responseBody: NotRequired[str]
    message: NotRequired[str]
    anomaly: NotRequired[str]


class Report(TypedDict):
    """Report é o conteúdo de report.json."""

    schemaVersion: int
    tool: str
    project: str
    profile: NotRequired[str]
    #: só parte dos cenários ou das transições foi executada
    partial: NotRequired[bool]
    context: NotRequired[Context]
    startedAt: str
    durationMs: int
    verdict: Verdict
    #: a política permite publicar
    approved: bool
    #: vereditos tolerados pela política
    allow: NotRequired[List[str]]
    versions: Dict[str, Version]
    scenarios: List[Scenario]


class Context(TypedDict):
    """Context diz o que estava em teste e de onde veio a execução. Só o CI preenche tudo."""

    #: dono/nome no GitHub
    repository: NotRequired[str]
    #: branch ou tag da candidata
    branch: NotRequired[str]
    commit: NotRequired[str]
    pullRequest: NotRequired[int]
    runUrl: NotRequired[str]


class Version(TypedDict):
    """Version identifica exatamente o que foi testado."""

    #: nome curto: a tag, a branch ou o que a pessoa escolheu
    label: str
    #: git, image, url ou path
    source: str
    #: o que foi pedido
    ref: str
    #: SHA do commit ou digest da imagem
    id: NotRequired[str]
    #: imagem com o digest, para baixar exatamente a mesma
    pinned: NotRequired[str]
    #: como a ref foi resolvida
    notice: NotRequired[str]


class Scenario(TypedDict):
    """Scenario é uma jornada e suas transições."""

    id: str
    test: str
    #: pode reprovar a entrega
    critical: bool
    verdict: Verdict
    reason: str
    divergence: NotRequired[Divergence]
    reproduce: str
    cells: List[Cell]


class Divergence(TypedDict):
    """Divergence é o primeiro ponto observável em que a transição difere dos controles."""

    run: int
    event: Event


class Cell(TypedDict):
    """Cell é uma transição com todas as repetições."""

    transition: str
    status: Verdict
    runs: List[Attempt]


class Attempt(TypedDict):
    """Attempt é uma execução isolada."""

    index: int
    status: Verdict
    durationMs: int
    error: NotRequired[str]
    warnings: NotRequired[List[str]]
    timeline: List[Event]
    evidence: List[Evidence]


class Evidence(TypedDict):
    """Evidence é um arquivo, com caminho relativo à pasta do relatório."""

    name: str
    path: str
    #: image, trace, video, log ou file
    kind: str


class Overview(TypedDict):
    """Overview resume um período."""

    days: int
    releases: int
    projects: int
    scenariosPassed: int
    scenariosTotal: int
    regressionsFixed: int
    regressionsOpen: List[Regression]


class Regression(TypedDict):
    """Regression é uma jornada que quebrou na troca de versão e ainda não voltou a passar na mesma branch."""

    project: str
    branch: str
    scenario: str
    releaseId: str
    since: str


class Project(TypedDict):
    """Project é uma aplicação e o que se sabe dela."""

    name: str
    #: versões em uso no período, da mais antiga à atual
    onAir: List[OnAir]
    #: última análise
    latest: NotRequired[Release]
    #: o servidor pode executar os testes deste projeto
    runnable: bool


class OnAir(TypedDict):
    """OnAir é a versão que passou a ser a referência A em um momento."""

    label: str
    id: str
    since: str


class Release(TypedDict):
    """Release é o resumo de uma análise: a troca de A para B em um projeto."""

    id: str
    project: str
    verdict: Verdict
    approved: bool
    partial: bool
    #: o que quebrou, em uma linha
    note: str
    a: Version
    b: Version
    scenariosPassed: int
    scenariosTotal: int
    context: Context
    startedAt: str
    durationMs: int
    receivedAt: str


class ReleaseDetail(Release):
    """ReleaseDetail traz o relatório completo."""

    report: Report


class RunRequest(TypedDict):
    """RunRequest pede uma execução na máquina do servidor. O que roda é o releaselab.yml declarado por quem o opera."""

    project: str
    a: NotRequired[str]
    b: NotRequired[str]
    profile: NotRequired[str]
    scenario: NotRequired[str]

#: RunStatus é o estado de uma execução.
RunStatus = Literal["queued", "running", "done", "failed", "canceled"]


class Run(RunRequest):
    """Run é uma execução pedida ao servidor."""

    id: str
    status: RunStatus
    error: NotRequired[str]
    releaseId: NotRequired[str]
    createdAt: str
    startedAt: NotRequired[str]
    finishedAt: NotRequired[str]


class Gate(TypedDict):
    """Gate diz se uma candidata pode ser publicada."""

    project: str
    candidate: str
    approved: bool
    verdict: Verdict
    #: versão A com que a candidata foi comparada
    baseline: str
    releaseId: str
    reason: str
