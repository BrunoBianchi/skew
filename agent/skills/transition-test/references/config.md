# releaselab.yml

Caminhos são relativos ao arquivo. Um campo desconhecido é erro, e `releaselab validate` aponta todos de uma vez.

- [Começo por tipo de aplicação](#começo-por-tipo-de-aplicação)
- [Todos os campos](#todos-os-campos)
- [Variáveis que o ReleaseLab define](#variáveis-que-o-releaselab-define)
- [Erros comuns](#erros-comuns)

## Começo por tipo de aplicação

**Servidor em Node.js, Python ou outra linguagem.** `start` precisa escutar na porta da variável `PORT`.

```yaml
project: loja
app:
  build: npm ci && npm run build
  start: npm start
versions:
  A: { git: auto }          # a versão em uso, baixada do GitHub
                            # B é o código desta pasta
scenarios:
  - id: pedido-durante-deploy
    test: tests/pedido.spec.ts
```

**Front-end sem servidor próprio.** `static` é a pasta do build; endereços sem extensão recebem o `index.html`, e
arquivo que não existe responde 404.

```yaml
app:
  build: npm ci && npm run build
  static: dist
```

**Imagens Docker.** `port` é a porta dentro do container. Use o digest: uma tag pode mudar entre o teste e o deploy.

```yaml
app:
  port: 8080
  health: /healthz
versions:
  A: { image: registro/loja@sha256:… }
  B: { image: registro/loja:candidata }
```

**Banco de dados.** Suba-o uma vez e recrie os dados antes de cada execução.

```yaml
app:
  env:
    DATABASE_URL: postgres://teste:teste@localhost:5432/loja_teste
hooks:
  setup: docker compose up -d --wait db
  before_each: ./scripts/recria-banco.sh
  teardown: docker compose down
```

**Monorepo.** `app.path` aponta para a aplicação, e vale também na versão baixada.

```yaml
app:
  path: apps/web
```

## Todos os campos

| Campo | Para quê |
|---|---|
| `project` | nome no relatório e no servidor; obrigatório |
| `origin` | endereço que o navegador usa; padrão `http://localhost` com uma porta livre. Fixe a porta se a aplicação confere a origem (CORS, cookies, login) |
| `repeat` | repetições de cada transição; use 2 ou mais para descobrir instabilidade |
| `app` | qualquer campo de versão, herdado por A e B |
| `versions.A`, `versions.B` | a versão em uso e a candidata; sem `B`, vale o código da pasta |

Em `app`, `versions.A` e `versions.B`:

| Campo | Para quê |
|---|---|
| `git` | branch, tag, commit ou uma palavra: `auto` (último deploy em production, senão a última release, senão a base da mudança), `deployed:<ambiente>`, `latest-release`, `base` |
| `repo` | `dono/nome`, para baixar de outro repositório; exige `git` |
| `path` | pasta da aplicação; com `git`, a mesma pasta na versão baixada |
| `image`, `port`, `docker_args` | imagem Docker, porta no container e argumentos extras do `docker run` |
| `url` | um ambiente de teste que já está no ar |
| `build` | comando executado uma vez, antes dos testes |
| `start` ou `static` | comando que sobe o servidor, ou a pasta gerada pelo build |
| `env` | variáveis; aceitam `${NOME}` |
| `health`, `health_timeout` | caminho que responde 2xx ou 3xx quando a versão está pronta, e a espera máxima (60s) |
| `label` | nome da versão no relatório; não vale em `app` |

Do teste:

| Campo | Para quê |
|---|---|
| `playwright.dir`, `playwright.config` | pasta do projeto de testes e o arquivo de configuração dele |
| `playwright.project` | projeto do Playwright, ou o navegador no pytest |
| `playwright.python` | interpretador ou comando, como `uv run python`; sem ele, usa o `.venv` do projeto |
| `playwright.timeout` | limite de cada execução; padrão 5m |
| `scenarios[].id`, `scenarios[].test`, `scenarios[].grep` | nome, arquivo e, se ele tem vários testes, qual |
| `scenarios[].transitions`, `scenarios[].repeat` | sobrepõem o padrão; sem os controles, uma falha não pode ser atribuída à troca |
| `scenarios[].critical` | `false` para um cenário que informa mas não reprova; pelo menos um precisa ser crítico |
| `profiles.<nome>` | `transitions`, `repeat` e `max_duration` por momento; já existem `quick` (só A-B, para antes do push) e `release` (completo) |
| `hooks.setup`, `hooks.before_each`, `hooks.teardown` | comandos antes de tudo, antes de cada execução e no fim |
| `probes.<nome>` | verificação somente leitura: `http` (um caminho da versão ativa) ou `command`, e `field` para um campo do JSON |
| `policy.allow` | vereditos que não reprovam: `FLAKY`, `INCONCLUSIVE`. Só para uma exceção decidida por uma pessoa |
| `privacy.redact_keys` | campos a mascarar, além de senha, token, cookie, e-mail, CPF e semelhantes |
| `privacy.capture_bodies` | `false` para não gravar o corpo das requisições |
| `privacy.send_evidence` | `true` para enviar também screenshots, trace e registros ao servidor; padrão `false` |

## Variáveis que o ReleaseLab define

| Variável | Conteúdo |
|---|---|
| `PORT` | porta em que o servidor deve escutar |
| `RELEASELAB_DATA_DIR` | pasta vazia, a mesma para A e B em cada execução; serve para um banco em arquivo |
| `RELEASELAB_RUN_ID` | identificador único, útil para nomear um banco por execução |
| `RELEASELAB_VERSION`, `RELEASELAB_TRANSITION` | qual versão está subindo e em que transição |

## Erros comuns

- **Falta uma variável na versão A.** O que é baixado do git não traz o `.env` ignorado. Declare em `env`.
- **A e B compilam na mesma pasta.** Com `path` igual nas duas, cada `build` precisa de uma saída própria, senão B
  sobrescreve A. Com `git`, cada versão já tem a própria pasta.
- **O Playwright sobe a aplicação sozinho.** Se a configuração tem `webServer`, desligue-o quando
  `process.env.RELEASELAB` existir.
- **O endereço está fixo no teste.** Use `page.goto('/')`; com `http://localhost:3000` o navegador não passa pelo
  ReleaseLab e o resultado é inconclusivo.
- **O `build` de B não faz o que o deploy faz.** Se o deploy mantém os arquivos antigos, ou roda uma migração, isso
  precisa aparecer aqui.
