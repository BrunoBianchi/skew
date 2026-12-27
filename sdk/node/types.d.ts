// Gerado por sdk/types_test.go a partir dos tipos em Go. Para atualizar: UPDATE=1 go test ./sdk

/** Verdict é o resultado de uma execução, célula ou cenário. */
export type Verdict = 'PASS' | 'FAIL' | 'TRANSITION_REGRESSION' | 'INCONCLUSIVE' | 'FLAKY';

/** Event é um fato observado. Todos os textos já chegam mascarados. */
export interface Event {
  offsetMs: number;
  kind: string;
  afterSwitch: boolean;
  version?: string;
  method?: string;
  path?: string;
  status?: number;
  resource?: string;
  contentType?: string;
  durationMs?: number;
  requestBody?: string;
  responseBody?: string;
  message?: string;
  anomaly?: string;
}

/** Report é o conteúdo de report.json. */
export interface Report {
  schemaVersion: number;
  tool: string;
  project: string;
  profile?: string;
  /** só parte dos cenários ou das transições foi executada */
  partial?: boolean;
  context?: Context;
  startedAt: string;
  durationMs: number;
  verdict: Verdict;
  /** a política permite publicar */
  approved: boolean;
  /** vereditos tolerados pela política */
  allow?: string[];
  versions: Record<string, Version>;
  scenarios: Scenario[];
}

/** Context diz o que estava em teste e de onde veio a execução. Só o CI preenche tudo. */
export interface Context {
  /** dono/nome no GitHub */
  repository?: string;
  /** branch ou tag da candidata */
  branch?: string;
  commit?: string;
  pullRequest?: number;
  runUrl?: string;
}

/** Version identifica exatamente o que foi testado. */
export interface Version {
  /** nome curto: a tag, a branch ou o que a pessoa escolheu */
  label: string;
  /** git, image, url ou path */
  source: string;
  /** o que foi pedido */
  ref: string;
  /** SHA do commit ou digest da imagem */
  id?: string;
  /** imagem com o digest, para baixar exatamente a mesma */
  pinned?: string;
  /** como a ref foi resolvida */
  notice?: string;
}

/** Scenario é uma jornada e suas transições. */
export interface Scenario {
  id: string;
  test: string;
  /** pode reprovar a entrega */
  critical: boolean;
  verdict: Verdict;
  reason: string;
  divergence?: Divergence;
  reproduce: string;
  cells: Cell[];
}

/** Divergence é o primeiro ponto observável em que a transição difere dos controles. */
export interface Divergence {
  run: number;
  event: Event;
}

/** Cell é uma transição com todas as repetições. */
export interface Cell {
  transition: string;
  status: Verdict;
  runs: Attempt[];
}

/** Attempt é uma execução isolada. */
export interface Attempt {
  index: number;
  status: Verdict;
  durationMs: number;
  error?: string;
  warnings?: string[];
  timeline: Event[];
  evidence: Evidence[];
}

/** Evidence é um arquivo, com caminho relativo à pasta do relatório. */
export interface Evidence {
  name: string;
  path: string;
  /** image, trace, video, log ou file */
  kind: string;
}

/** Overview resume um período. */
export interface Overview {
  days: number;
  releases: number;
  projects: number;
  scenariosPassed: number;
  scenariosTotal: number;
  regressionsFixed: number;
  regressionsOpen: Regression[];
}

/** Regression é uma jornada que quebrou na troca de versão e ainda não voltou a passar na mesma branch. */
export interface Regression {
  project: string;
  branch: string;
  scenario: string;
  releaseId: string;
  since: string;
}

/** Project é uma aplicação e o que se sabe dela. */
export interface Project {
  name: string;
  /** versões em uso no período, da mais antiga à atual */
  onAir: OnAir[];
  /** última análise */
  latest?: Release;
  /** o servidor pode executar os testes deste projeto */
  runnable: boolean;
}

/** OnAir é a versão que passou a ser a referência A em um momento. */
export interface OnAir {
  label: string;
  id: string;
  since: string;
}

/** Release é o resumo de uma análise: a troca de A para B em um projeto. */
export interface Release {
  id: string;
  project: string;
  verdict: Verdict;
  approved: boolean;
  partial: boolean;
  /** o que quebrou, em uma linha */
  note: string;
  a: Version;
  b: Version;
  scenariosPassed: number;
  scenariosTotal: number;
  context: Context;
  startedAt: string;
  durationMs: number;
  receivedAt: string;
}

/** ReleaseDetail traz o relatório completo. */
export interface ReleaseDetail extends Release {
  report: Report;
}

/** RunRequest pede uma execução na máquina do servidor. O que roda é o releaselab.yml declarado por quem o opera. */
export interface RunRequest {
  project: string;
  a?: string;
  b?: string;
  profile?: string;
  scenario?: string;
}

/** RunStatus é o estado de uma execução. */
export type RunStatus = 'queued' | 'running' | 'done' | 'failed' | 'canceled';

/** Run é uma execução pedida ao servidor. */
export interface Run extends RunRequest {
  id: string;
  status: RunStatus;
  error?: string;
  releaseId?: string;
  createdAt: string;
  startedAt?: string;
  finishedAt?: string;
}

/** Gate diz se uma candidata pode ser publicada. */
export interface Gate {
  project: string;
  candidate: string;
  approved: boolean;
  verdict: Verdict;
  /** versão A com que a candidata foi comparada */
  baseline: string;
  releaseId: string;
  reason: string;
}
