# Configuração

Tudo fica em `releaselab.yml`. Caminhos são relativos a esse arquivo. Um campo desconhecido é erro, para que um nome
digitado errado não passe em silêncio. Confira com `releaselab validate`.

## Exemplo completo

```yaml
project: estoque-web
origin: http://localhost:8080
repeat: 2

app:                                # valores comuns às duas versões
  path: apps/web
  build: npm ci && npm run build
  start: node server.js
  health: /healthz
  env:
    DATABASE_URL: postgres://teste:teste@localhost:5432/loja_teste

versions:
  A: { git: auto }                  # sem B, vale o código da pasta atual

playwright:
  project: chromium

hooks:
  setup: docker compose up -d --wait db
  before_each: ./scripts/recria-banco.sh
  teardown: docker compose down

probes:
  totalDePedidos: { http: /api/orders/total, field: total }

scenarios:
  - id: pedido-durante-deploy
    test: tests/pedido.spec.ts
```

## Raiz

| Campo | Padrão | Descrição |
|---|---|---|
| `project` | obrigatório | nome no relatório e no servidor |
| `origin` | `http://localhost` | endereço que o navegador usa; sem porta, uma livre é escolhida |
| `repeat` | `1` | repetições de cada transição; use 2 ou mais para detectar instabilidade |
| `app` | | qualquer campo de versão, menos `label`, herdado por A e B |

Defina `origin` com porta se a aplicação valida a origem (CORS, cookies, login). Nomes fictícios como
`http://app.test:8080` funcionam no Chromium, mas só `localhost` tem service workers sem HTTPS.

## `versions.A` e `versions.B`

`A` é a versão em uso; `B`, a candidata. Sem `B`, vale o código da pasta atual.

| Campo | Descrição |
|---|---|
| `label` | nome da versão no relatório; sem ele, a ref, a imagem ou a pasta |
| `git` | branch, tag, SHA ou uma das palavras abaixo; baixa do GitHub |
| `repo` | `dono/nome`, para baixar de outro repositório; exige `git` |
| `path` | pasta da aplicação; com `git`, a mesma pasta na versão baixada |
| `image` | imagem Docker; exige `port`. Prefira o digest: uma tag pode mudar entre o teste e o deploy |
| `url` | endereço de um ambiente de teste que você já subiu |
| `build` | comando executado uma vez, antes dos testes |
| `start` | comando que sobe o servidor na porta `PORT` |
| `static` | pasta gerada pelo build, servida como SPA; alternativa a `start` |
| `port` | porta que a aplicação escuta no container |
| `docker_args` | argumentos extras de `docker run`, como `["--network", "loja"]` |
| `env` | variáveis; aceitam `${NOME}` do ambiente ou da tabela abaixo |
| `health` | caminho que responde 2xx ou 3xx quando a versão está pronta |
| `health_timeout` | espera máxima; padrão `60s` |

| Palavra em `git` | Versão |
|---|---|
| `deployed` | último deploy com sucesso no ambiente `production` do GitHub; outro ambiente com `deployed:nome` |
| `latest-release` | última release publicada; se uma release está em teste, a anterior a ela |
| `base` | em pull request, o commit base; em push, o anterior; fora do CI, a branch padrão |
| `auto` | a primeira que existir, nesta ordem: `deployed`, `latest-release`, `base` |

A versão baixada só contém o que está no repositório: um `.env` ignorado pelo git não vai junto. Declare esses valores
em `env`.

Variáveis disponíveis em cada execução:

| Variável | Conteúdo |
|---|---|
| `PORT` | porta em que o servidor deve escutar |
| `RELEASELAB_DATA_DIR` | pasta vazia, compartilhada por A e B na mesma execução |
| `RELEASELAB_RUN_ID` | identificador único, útil para nomear um banco |
| `RELEASELAB_VERSION` | `A` ou `B` |
| `RELEASELAB_TRANSITION` | `A-A`, `B-B` ou `A-B` (hooks, probes e testes) |

Em containers, a pasta de dados é montada em `/releaselab-data`, e a máquina responde por `host.docker.internal`.

## `playwright`

| Campo | Padrão | Descrição |
|---|---|---|
| `dir` | `.` | pasta do projeto de testes |
| `config` | | arquivo de configuração, relativo a `dir` |
| `project` | | projeto do Playwright; em Python, o navegador passado ao pytest |
| `python` | o `.venv` do projeto | interpretador dos testes em Python; aceita um comando, como `uv run python` |
| `timeout` | `5m` | limite de cada execução |

Se o `playwright.config.ts` sobe a aplicação com `webServer`, desligue-o quando `process.env.RELEASELAB` existir: aqui
quem sobe a aplicação é o ReleaseLab.

## `scenarios`

| Campo | Descrição |
|---|---|
| `id` | letras, números, ponto, hífen e sublinhado |
| `test` | arquivo do teste, relativo a `playwright.dir`; `.py` roda com pytest, o resto com o Playwright de Node.js |
| `grep` | seleciona um teste quando o arquivo tem vários |
| `transitions` | padrão `[A-A, B-B, A-B]` |
| `repeat` | sobrepõe o valor da raiz |
| `critical` | `false` para um cenário que informa mas não reprova; pelo menos um precisa ser crítico |

Sem os controles A-A e B-B, uma falha não pode ser atribuída à transição, e o veredito é `FAIL`.

## `profiles`

O tamanho da execução muda com o momento. `releaselab run --profile <nome>` troca, em todos os cenários, os campos que o
perfil define.

| Campo | Descrição |
|---|---|
| `transitions` | transições a executar |
| `repeat` | repetições de cada uma |
| `max_duration` | limite de tempo da execução inteira; ao estourar, o resultado é inconclusivo |

Dois já existem, e podem ser ajustados: `quick`, só com A-B e até 3 minutos, para antes do push; e `release`, com a matriz
completa e até 15 minutos. Um perfil sem os três controles gera um resultado parcial, que nunca aprova uma release.

```yaml
profiles:
  release: { repeat: 3, max_duration: 25m }
```

## `hooks`

| Campo | Quando roda |
|---|---|
| `setup` | uma vez, antes de tudo |
| `before_each` | antes de cada execução; use-o para deixar o banco sempre no mesmo estado |
| `teardown` | uma vez, no fim, mesmo se algo falhar |

Comparar transições só faz sentido partindo do mesmo ponto.

## `probes`

Verificações que o teste chama com `release.readOnlyProbe('nome')`, ou `release.read_only_probe("nome")` em Python. Uma
tela que diz "salvo" não prova que o pedido existe uma única vez.

| Campo | Descrição |
|---|---|
| `http` | caminho consultado com GET na versão ativa |
| `command` | comando cuja saída é o valor, interpretada como JSON quando possível |
| `field` | campo do JSON, como `dados.total` |

Um `command` não é restringido: use credenciais somente leitura.

## `policy` e `privacy`

| Campo | Descrição |
|---|---|
| `policy.allow` | vereditos que não reprovam: `FLAKY`, `INCONCLUSIVE` |
| `privacy.redact_keys` | campos a mascarar, além de senha, token, cookie, e-mail, CPF e semelhantes |
| `privacy.capture_bodies` | `false` para não gravar nenhum corpo de requisição |
| `privacy.send_evidence` | `true` para enviar também screenshots, trace e registros ao servidor; padrão `false` |

A máscara vale para a linha do tempo e para os registros em texto. **Trace e screenshots gravam o que a aplicação
mostra**: use dados fictícios.

## A fixture `release`

Em TypeScript ou JavaScript:

```ts
import { test, expect } from 'releaselab/playwright';

test('pedido durante o deploy', async ({ page, release }) => {
  await page.goto('/pedidos/novo');
  await page.getByLabel('Quantidade').fill('10');
  await release.switchTo('B');
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByText('Pedido salvo')).toBeVisible();
});
```

Em Python, com `pytest-playwright` e a API síncrona, a fixture chega sem import:

```python
def test_pedido_durante_o_deploy(page, release):
    page.goto("/pedidos/novo")
    page.get_by_label("Quantidade").fill("10")
    release.switch_to("B")
    page.get_by_role("button", name="Salvar").click()
    expect(page.get_by_text("Pedido salvo")).to_be_visible()
```

| Node.js | Python | Descrição |
|---|---|---|
| `switchTo('B')` | `switch_to("B")` | simula o deploy; só B é aceito, e chamadas repetidas não têm efeito |
| `readOnlyProbe(nome)` | `read_only_probe(nome)` | executa uma probe |
| `active` | `active` | falso fora do ReleaseLab, onde a troca não faz nada |

O `releaselab run` entrega a fixture ao projeto. Para o editor reconhecer os tipos antes disso, instale o pacote
`releaselab` ou, em Node.js, rode `releaselab sdk`.

Com fixtures próprias em TypeScript, combine as duas:

```ts
import { mergeTests } from '@playwright/test';
import { test as release } from 'releaselab/playwright';
import { test as minha } from './fixtures';

export const test = mergeTests(minha, release);
```
