import type {
  Expect,
  PlaywrightTestArgs,
  PlaywrightTestOptions,
  PlaywrightWorkerArgs,
  PlaywrightWorkerOptions,
  TestType,
} from '@playwright/test';

export interface Release {
  /** `true` quando o teste roda pelo ReleaseLab; `false` na suíte normal. */
  readonly active: boolean;
  /**
   * Checkpoint: a versão B sobe e passa a atender a mesma origem, sem recarregar a página.
   * Nos controles A-A e B-B a versão não muda. Fora do ReleaseLab não faz nada.
   */
  switchTo(version: 'B'): Promise<void>;
  /** Executa uma verificação declarada em `probes` no releaselab.yml. */
  readOnlyProbe<T = unknown>(name: string): Promise<T>;
}

export const test: TestType<
  PlaywrightTestArgs & PlaywrightTestOptions & { release: Release },
  PlaywrightWorkerArgs & PlaywrightWorkerOptions
>;
export const expect: Expect;
