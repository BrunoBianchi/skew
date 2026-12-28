# ReleaseLab

**Seu código passou nos testes. Mas quem está usando a aplicação sobrevive ao próximo deploy?**

Testes comuns rodam na versão atual ou na nova. Nenhum deles reproduz quem abriu a página antes da atualização e clicou
em Salvar depois. O ReleaseLab reproduz: abre a versão em uso em um navegador real, troca o servidor pela versão nova no
meio da jornada, sem recarregar a aba, e confere o resultado.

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

A aplicação pode estar em qualquer linguagem. Os testes são os que você já escreve com Playwright, em Node.js ou em
Python.

## Começar

**1. Instale**, na linguagem dos seus testes:

```sh
# Node.js 18 ou mais novo
npm install -D https://github.com/BrunoBianchi/skew/releases/download/v1.0.0/releaselab-1.0.0.tgz @playwright/test
npx playwright install chromium

# Python 3.9 ou mais novo
pip install https://github.com/BrunoBianchi/skew/releases/download/v1.0.0/releaselab-1.0.0-py3-none-any.whl pytest-playwright
playwright install chromium
```

Os pacotes são para Linux e macOS. Para instalar só o comando, com Go 1.25 ou mais novo:
`go install github.com/BrunoBianchi/skew/cmd/releaselab@latest`.

**2. Crie os arquivos** com `releaselab init` (em Node.js, `npx releaselab init`): a configuração, um teste de exemplo e o
workflow do GitHub. Nada que já existe é alterado.

**3. Confira como a aplicação sobe**, em `releaselab.yml`:

```yaml
project: minha-aplicacao

app:
  build: npm ci && npm run build
  start: npm start          # precisa escutar na porta da variável PORT

versions:
  A:
    git: auto               # a versão em uso, baixada do GitHub; B é o código desta pasta

scenarios:
  - id: pedido-durante-deploy
    test: tests/releaselab.spec.ts
```

**4. Marque o momento do deploy** em um teste, novo ou existente. Em TypeScript ou JavaScript:

```ts
import { test, expect } from 'releaselab/playwright';

test('pedido durante o deploy', async ({ page, release }) => {
  await page.goto('/pedidos/novo');
  await page.getByLabel('Quantidade').fill('10');
  await release.switchTo('B'); // o deploy acontece aqui, com a página aberta
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByText('Pedido salvo')).toBeVisible();
});
```

Em Python:

```python
from playwright.sync_api import expect


def test_pedido_durante_o_deploy(page, release):
    page.goto("/pedidos/novo")
    page.get_by_label("Quantidade").fill("10")
    release.switch_to("B")  # o deploy acontece aqui, com a página aberta
    page.get_by_role("button", name="Salvar").click()
    expect(page.get_by_text("Pedido salvo")).to_be_visible()
```

Na sua suíte normal, a troca não faz nada, e o mesmo teste continua valendo.

**5. Rode** com `releaselab run`.

## Automatizar no GitHub

```sh
releaselab github install
```

O comando abre um pull request no seu repositório. Depois do merge, o teste roda sozinho em cada pull request, na merge
queue e em cada nova tag ou release, sempre contra a versão que está no ar. O resultado é comentado no pull request.

Para uma versão quebrada não ser publicada, faça o job de publicação depender do teste:

```yaml
jobs:
  transicao:
    permissions: { contents: read, deployments: read, pull-requests: write }
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@main
    with:
      profile: release

  publicar:
    needs: transicao
    environment: production   # registra o deploy, que passa a ser a versão em uso da próxima vez
```

O [guia do GitHub](docs/GITHUB.md) traz o exemplo completo, as entradas, a segurança e o check próprio.

## Vereditos

| Veredito | Significado | Saída |
|---|---|---|
| `PASS` | a jornada termina bem em todas as transições | 0 |
| `TRANSITION_REGRESSION` | cada versão funciona sozinha, mas a troca quebra a jornada | 1 |
| `FAIL` | a versão nova falha mesmo sem troca | 1 |
| `FLAKY` | as repetições divergem | 1 |
| `INCONCLUSIVE` | o teste não exercitou o que deveria, e o relatório diz por quê | 2 |

Um erro de configuração ou de ambiente também sai com 2, e uma falha do próprio ReleaseLab, com 3. Só o 0 libera a
entrega.

## Comandos

| Comando | O que faz |
|---|---|
| `releaselab init` | cria a configuração, um teste de exemplo e o workflow |
| `releaselab validate` | confere a configuração sem executar nada |
| `releaselab run` | executa os cenários; `--profile quick` antes do push, `--profile release` antes de publicar |
| `releaselab compare --baseline IMAGEM --candidate IMAGEM` | compara duas imagens Docker |
| `releaselab reproduce` | repete um cenário do último relatório, com as mesmas versões |
| `releaselab report --format html` | mostra o último relatório em Markdown, HTML, JUnit ou JSON |
| `releaselab github install` | abre o pull request com a automação |
| `releaselab hooks install` | confere no commit e testa rápido no push, na sua máquina; não troca hooks que já existem |
| `releaselab gate`, `releaselab sync` | consultam o servidor e reenviam o que não chegou a ele |
| `releaselab mcp` | oferece os testes a um agente de programação |

`run`, `compare` e `reproduce` aceitam `--json`. Os relatórios ficam em `.releaselab/`, que o git ignora. De um script, use
os pacotes de [Node.js](sdk/node) e [Python](sdk/python), que têm uma função `run` e um cliente do servidor.

## Servidor

Opcional, em Go com PostgreSQL. Reúne os resultados de vários projetos, responde se uma versão pode ser publicada, escreve
um check no commit e executa os testes dos projetos que você autorizar. O teste nunca depende dele.

```sh
export POSTGRES_PASSWORD="$(openssl rand -hex 24)"
docker compose -f deploy/compose.yml up -d
docker compose -f deploy/compose.yml exec api /usr/local/bin/releaselab-api token create --org empresa --name ci
```

O [guia do servidor](docs/SERVIDOR.md) cobre tokens, API, GitHub App e retenção.

## Inteligência artificial

Quem dá o veredito são regras fixas. A IA ajuda a escrever o teste e a entender a falha, e é opcional.

- **Plugin do Claude Code**, com skills, subagentes e o servidor MCP:

  ```
  /plugin install releaselab --marketplace BrunoBianchi/skew
  ```

- **[Agente de diagnóstico](agent/README.md)**, em Python com LangGraph, LangChain e RAG. Explica a causa com citações do
  código, propõe a correção e, se você pedir, confere com o motor se ela funciona: `releaselab-agent diagnose --verify`.
- **Outros agentes** usam o motor pelo Model Context Protocol, com o comando `releaselab mcp`.

## Exemplos

| Exemplo | O que quebra | Correção |
|---|---|---|
| [`examples/estoque`](examples/estoque) | a API renomeia um campo | aceitar os dois nomes durante a transição |
| [`examples/vite-skew`](examples/vite-skew) | a aba antiga pede um arquivo que o deploy apagou | manter os arquivos da versão anterior |
| [`examples/agenda`](examples/agenda), em Python | cada deploy sorteia outra chave e derruba as sessões | a mesma chave nas duas versões |

```sh
cd examples && npm ci && npx playwright install chromium
releaselab run -c estoque/releaselab.yml             # quebra
releaselab run -c estoque/releaselab.corrigido.yml   # passa
```

## Documentação

- [Configuração](docs/CONFIGURACAO.md): todos os campos do `releaselab.yml`
- [GitHub](docs/GITHUB.md): instalação, publicação só depois do teste e check próprio
- [Servidor](docs/SERVIDOR.md): instalação, API e operação
- [Agente de IA](agent/README.md): diagnóstico, plugin e limites
- [Arquitetura](docs/ARQUITETURA.md): decisões, segurança e limites

Para mudar este repositório, comece pelo [`AGENTS.md`](AGENTS.md), que serve a pessoas e a agentes. Uma tag `vX.Y.Z`
publica os binários e os pacotes.
