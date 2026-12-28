import type { Gate, Overview, Project, Release, ReleaseDetail, Report, Run, RunRequest, Verdict } from './types';

export * from './types';

export interface RunOptions {
  /** Caminho do releaselab.yml. Padrão: `releaselab.yml` em `cwd`. */
  config?: string;
  /** Ref git da versão A: branch, tag, SHA, `auto`, `deployed`, `latest-release` ou `base`. */
  a?: string;
  /** Ref git da versão B. */
  b?: string;
  imageA?: string;
  imageB?: string;
  /** `quick`, `release` ou um perfil declarado na configuração. */
  profile?: string;
  scenario?: string;
  transition?: 'A-A' | 'B-B' | 'A-B';
  repeat?: number;
  /** Pasta do relatório. Padrão: `.releaselab/report` ao lado da configuração. */
  out?: string;
  cwd?: string;
  /** Variáveis acrescentadas às do processo atual. */
  env?: Record<string, string>;
  /** Interrompe o teste e derruba os servidores que ele subiu. */
  signal?: AbortSignal;
}

/**
 * Executa `releaselab run` e devolve o relatório, aprovado ou não. Só `report.approved` libera a entrega.
 * Rejeita com `ReleaseLabError` quando não foi possível testar. O progresso sai em `process.stderr`.
 */
export function run(options?: RunOptions): Promise<Report>;

/** Não foi possível testar ou falar com o servidor. Uma jornada que quebra não é um erro: está no relatório. */
export class ReleaseLabError extends Error {
  /** Código HTTP, quando o erro veio do servidor. */
  readonly status?: number;
}

export interface ClientOptions {
  /** Padrão: `RELEASELAB_SERVER_URL`. */
  url?: string;
  /** Padrão: `RELEASELAB_SERVER_TOKEN`. */
  token?: string;
  /** Limite de cada pedido, em milissegundos. Padrão: 30000. */
  timeout?: number;
  /** Aceita `http://` fora da própria máquina. O token trafega sem proteção. */
  allowHttp?: boolean;
}

/** Consulta resultados e pede execuções a um `releaselab-api`. */
export class Client {
  constructor(options?: ClientOptions);
  /** Resume os últimos dias: releases analisadas, cenários e regressões abertas. */
  overview(filter?: { days?: number; project?: string }): Promise<Overview>;
  /** Lista os projetos com as versões em uso no período. */
  projects(filter?: { days?: number }): Promise<Project[]>;
  /** Lista as análises, da mais recente à mais antiga. Para continuar, passe em `before` o último `startedAt`. */
  releases(filter?: {
    project?: string;
    verdict?: Verdict;
    branch?: string;
    pull?: number;
    before?: string;
    limit?: number;
  }): Promise<Release[]>;
  /** Traz uma análise com o relatório completo. */
  release(id: string): Promise<ReleaseDetail>;
  /** Apaga uma análise e as evidências dela. Exige um token admin. */
  deleteRelease(id: string): Promise<void>;
  /** Baixa um arquivo de evidência, pelo `path` que está no relatório. */
  evidence(releaseId: string, path: string): Promise<Uint8Array>;
  /** Pede ao servidor que teste um projeto que ele tem declarado. */
  startRun(project: string, options?: Omit<RunRequest, 'project'>): Promise<Run>;
  /** Lista as execuções pedidas ao servidor. */
  runs(filter?: { project?: string; limit?: number }): Promise<Run[]>;
  /** Diz em que estado está uma execução. */
  runStatus(id: string): Promise<Run>;
  /** Traz o progresso de uma execução, como o comando mostraria no terminal. */
  runLog(id: string): Promise<string>;
  /** Tira da fila ou interrompe uma execução. Não muda uma que já terminou. */
  cancelRun(id: string): Promise<Run>;
  /** Espera uma execução terminar. `done` diz que há um resultado, não que ele foi aprovado. */
  wait(id: string, options?: { timeout?: number; interval?: number }): Promise<Run>;
  /**
   * Pergunta se a candidata, um commit ou digest de imagem, pode ser publicada. A reprovada volta com `approved`
   * falso. A que nunca foi testada rejeita com `status` 404: a falta de resultado não é uma aprovação.
   */
  gate(project: string, candidate: string, filter?: { baseline?: string }): Promise<Gate>;
}
