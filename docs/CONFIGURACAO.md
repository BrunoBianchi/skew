# Configuração

Tudo fica em `releaselab.yml`. Caminhos são relativos a esse arquivo. Um campo desconhecido é erro, para
que um nome digitado errado não passe em silêncio. Confira com `releaselab validate`.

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
  A: { git: latest-release }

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
| `project` | obrigatório | nome no relatório |
| `origin` | `http://localhost` | endereço que o navegador usa; sem porta, uma livre é escolhida |
| `repeat` | `1` | repetições de cada transição; use 2 ou mais para detectar instabilidade |
| `app` | | qualquer campo de versão, herdado por A e B |

Defina `origin` com porta se a aplicação valida a origem (CORS, cookies, login). Nomes fictícios como
`http://app.test:8080` funcionam no Chromium, mas só `localhost` tem service workers sem HTTPS.

## `versions.A` e `versions.B`

`A` é a versão em uso; `B`, a candidata. Sem `B`, vale o código da pasta atual.

| Campo | Descrição |
|---|---|
| `git` | branch, tag, SHA, `auto`, `base` ou `latest-release`; baixa do GitHub |
| `repo` | `dono/nome`, para baixar de outro repositório; exige `git` |
| `path` | pasta da aplicação; com `git`, a mesma pasta na versão baixada |
| `image` | imagem Docker; exige `port` |
| `url` | endereço de um ambiente que você já subiu |
| `build` | comando executado uma vez, antes dos testes |
| `start` | comando que sobe o servidor na porta `PORT` |
| `static` | pasta gerada pelo build, servida como SPA; alternativa a `start` |
| `port` | porta que a aplicação escuta no container |
| `docker_args` | argumentos extras de `docker run`, como `["--network", "loja"]` |
| `env` | variáveis; aceitam `${NOME}` do ambiente ou da tabela abaixo |
| `health` | caminho que responde 2xx ou 3xx quando a versão está pronta |
| `health_timeout` | espera máxima; padrão `60s` |

A versão baixada só contém o que está no repositório: um `.env` ignorado pelo git não vai junto. Declare
esses valores em `env`.

Variáveis disponíveis em cada execução:

| Variável | Conteúdo |
|---|---|
| `PORT` | porta em que o servidor deve escutar |
| `RELEASELAB_DATA_DIR` | pasta vazia, compartilhada por A e B na mesma execução |
| `RELEASELAB_RUN_ID` | identificador único, útil para nomear um banco |
| `RELEASELAB_VERSION` | `A` ou `B` |
| `RELEASELAB_TRANSITION` | `A-A`, `B-B` ou `A-B` (hooks, probes e testes) |

Em containers, a pasta de dados é montada em `/releaselab-data`, e a máquina responde por
`host.docker.internal`.

## `playwright`

| Campo | Padrão | Descrição |
|---|---|---|
| `dir` | `.` | pasta do projeto de testes |
| `config` | | arquivo de configuração, relativo a `dir` |
| `project` | | projeto do Playwright |
| `timeout` | `5m` | limite de cada execução |

Se o `playwright.config.ts` sobe a aplicação com `webServer`, desligue-o quando `process.env.RELEASELAB`
existir: aqui quem sobe a aplicação é o ReleaseLab.

## `scenarios`

| Campo | Descrição |
|---|---|
| `id` | letras, números, ponto, hífen e sublinhado |
| `test` | arquivo do teste, relativo a `playwright.dir` |
| `grep` | seleciona um teste quando o arquivo tem vários |
| `transitions` | padrão `[A-A, B-B, A-B]` |
| `repeat` | sobrepõe o valor da raiz |

Sem os controles A-A e B-B, uma falha não pode ser atribuída à transição e o veredito é `FAIL`.

## `hooks`

`setup` e `teardown` rodam uma vez. `before_each` roda antes de cada execução; use-o para deixar o banco
sempre no mesmo estado, porque comparar transições só faz sentido partindo do mesmo ponto.

## `probes`

Verificações que o teste chama com `release.readOnlyProbe('nome')`. Uma tela que diz "salvo" não prova que
o pedido existe uma única vez.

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

A máscara vale para a linha do tempo. Trace, screenshots e logs gravam o que a aplicação mostra.

## A fixture `release`

```ts
import { test, expect } from '@releaselab/playwright';
```

O pacote é instalado pelo `releaselab run`. Para o editor reconhecer os tipos antes disso, rode
`releaselab sdk`.

| Membro | Descrição |
|---|---|
| `switchTo('B')` | simula o deploy; só `'B'` é aceito, e chamadas repetidas não têm efeito |
| `readOnlyProbe(nome)` | executa uma probe |
| `active` | `false` fora do ReleaseLab, onde `switchTo` não faz nada |

Com fixtures próprias, combine as duas:

```ts
import { mergeTests } from '@playwright/test';
import { test as release } from '@releaselab/playwright';
import { test as minha } from './fixtures';

export const test = mergeTests(minha, release);
```
