# ReleaseLab

**Seu código passou nos testes. Mas quem está usando a aplicação sobrevive ao próximo deploy?**

Testes comuns rodam na versão atual ou na nova. Nenhum deles reproduz quem abriu a página antes da
atualização e clicou em Salvar depois. O ReleaseLab reproduz: abre a versão em uso em um navegador real,
troca o servidor pela versão nova no meio da jornada, sem recarregar a aba, e confere o resultado.

```text
cenário pedido-durante-deploy
  A-A  #1  PASS            2.0s
  B-B  #1  PASS            1.8s
  A-B  #1  FAIL            6.9s  Error: expect(locator).toHaveText(expected) failed
  => TRANSITION_REGRESSION  As duas versões passam isoladas, mas a jornada quebra quando a versão muda no meio.
```

O relatório mostra o ponto em que a jornada divergiu. Aqui, a API renomeou um campo:

```text
POST /api/orders → HTTP 400     enviado: {"quantidade":10}     resposta: {"error":"campo quantity ausente"}
```

## Usar no seu repositório

Pré-requisitos: um projeto com `package.json`, `package-lock.json` e `@playwright/test`.

**1. Crie os arquivos.** Com [Go](https://go.dev/dl/) 1.24 ou mais novo, na raiz do repositório da aplicação:

```sh
go install github.com/BrunoBianchi/skew/cmd/releaselab@latest
releaselab init
```

Isso cria `releaselab.yml`, `tests/releaselab.spec.ts` e `.github/workflows/releaselab.yml`, sem alterar
arquivos existentes.

**2. Diga como a aplicação sobe**, em `releaselab.yml`:

```yaml
project: minha-aplicacao

app:
  build: npm ci && npm run build
  start: npm start          # deve escutar na porta da variável PORT

versions:
  A:
    git: auto               # baixada do GitHub: última release ou, sem release, a base do PR
                            # B é o código da pasta atual

scenarios:
  - id: pedido-durante-deploy
    test: tests/releaselab.spec.ts
```

**3. Marque o momento do deploy** em um teste Playwright, novo ou existente:

```ts
import { test, expect } from '@releaselab/playwright';

test('pedido durante o deploy', async ({ page, release }) => {
  await page.goto('/pedidos/novo');
  await page.getByLabel('Quantidade').fill('10');

  await release.switchTo('B');

  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByText('Pedido salvo')).toBeVisible();
});
```

**4. Rode** com `releaselab run`, ou abra um pull request.

## GitHub Actions

O workflow gerado chama o deste repositório:

```yaml
jobs:
  transicao:
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@main
```

A cada pull request ele baixa a versão A do GitHub, compila as duas, executa a matriz, comenta o
resultado no PR e anexa o relatório completo. O job falha se a jornada quebrar.

Se a aplicação precisa de mais do que Node.js e Docker, monte o job e use a action direto:

```yaml
permissions:
  contents: read
  pull-requests: write
steps:
  - uses: actions/checkout@v6
  - uses: actions/setup-node@v6
    with: { node-version: 22 }
  - run: npm ci && npx playwright install --with-deps chromium
  - uses: BrunoBianchi/skew@main
    with:
      a: latest-release
```

As entradas estão em [`action.yml`](action.yml).

## Vereditos

| Veredito | Significado | Saída |
|---|---|---|
| `PASS` | a jornada termina bem em todas as transições | 0 |
| `TRANSITION_REGRESSION` | cada versão funciona sozinha, mas a troca quebra a jornada | 1 |
| `FAIL` | a versão nova falha mesmo sem troca | 1 |
| `FLAKY` | as repetições divergem | 1 |
| `INCONCLUSIVE` | o teste não exercitou o que deveria, e o relatório diz por quê | 3 |

## Exemplos

| Exemplo | O que quebra | Correção |
|---|---|---|
| [`examples/vite-skew`](examples/vite-skew) | a aba antiga pede um chunk que o deploy apagou | manter os arquivos da versão anterior |
| [`examples/estoque`](examples/estoque) | a API renomeia um campo | aceitar os dois nomes durante a transição |

```sh
cd examples && npm install && npx playwright install chromium
releaselab run -c estoque/releaselab.yml             # quebra
releaselab run -c estoque/releaselab.corrigido.yml   # passa
```

## Documentação

- [Configuração](docs/CONFIGURACAO.md): todos os campos do `releaselab.yml`
- [Arquitetura](docs/ARQUITETURA.md): decisões, segurança e limites

## Desenvolvimento

```sh
go test -race ./...
RELEASELAB_E2E=1 go test ./e2e -v     # exige npm install em examples/
```

Uma tag `vX.Y.Z` publica os binários para Linux e macOS.
