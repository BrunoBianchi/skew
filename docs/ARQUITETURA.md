# Arquitetura do ReleaseLab

O ReleaseLab responde a uma pergunta: **quem estava com a aplicação aberta sobrevive ao próximo deploy?**
Ele abre a versão A em um navegador real, executa uma jornada, troca o servidor para a versão B no meio
dela, sem recarregar a aba, e verifica se a jornada termina como esperado.

São três partes, e só a primeira é obrigatória:

| Parte | Feita em | Papel |
|---|---|---|
| Motor, comando `releaselab` | Go | sobe as versões, troca uma pela outra no meio da jornada e dá o veredito |
| Pacotes `releaselab` | Python e Node.js | o comando, a fixture `release` dos testes e o cliente do servidor |
| Servidor, `releaselab-api` | Go e PostgreSQL | reúne os resultados de vários projetos e executa o motor a pedido |

Os pacotes são finos porque os testes de navegador que as equipes já têm são escritos com Playwright, em
Python ou em TypeScript, e reaproveitá-los é requisito. Nenhuma regra é reescrita neles: quem sobe, troca e
julga é sempre o motor em Go.

## Visão geral

### O motor

```text
  GitHub ──(git fetch da versão A e/ou B)──┐
                                           v
┌───────────────────────── máquina de teste ou runner de CI ─────────────────────────┐
│                                                                                    │
│   releaselab (Go)                                                                  │
│   ├── gitsource    baixa cada versão em um worktree isolado                        │
│   ├── launcher     sobe A e B (docker, comando, pasta estática ou URL)             │
│   ├── proxy        origem única; troca A→B atomicamente; grava a linha do tempo    │
│   ├── control      API local com token: begin, switch, probe, event                │
│   ├── playwright   executa o teste existente, em Node ou em Python                 │
│   ├── verdict      compara A-A, B-B e A-B e classifica                             │
│   └── report       JSON, HTML, JUnit e Markdown                                    │
│                                                                                    │
│   Chromium ──> proxy (http://localhost:PORTA) ──> A   (antes do checkpoint)        │
│       ^                                      └──> B   (depois do checkpoint)       │
│       │                                                                            │
│   teste Playwright + fixture release ── troca para B ───> control                  │
└────────────────────────────────────────────────────────────────────────────────────┘
```

O motor funciona sozinho e sem rede: não há conta nem telemetria. As conexões externas são as que o próprio
projeto pede (`git fetch`, `docker pull`, `npm ci`, `pip install`) e, se você configurar um servidor, o envio
do resultado.

### O servidor

```text
  CI ou máquina de quem desenvolve             servidor                             quem consulta
┌──────────────────────────────┐           ┌──────────────────────────────┐       ┌───────────────┐
│ releaselab run               │ resultado │ releaselab-api (Go)          │       │ Client Python │
│   testes em Python ou Node   │ ────────> │   tokens e organizações      │ <──── │ Client Node   │
└──────────────────────────────┘   HTTPS   │   fila ──> motor             │ HTTPS │ painel        │
                                           │   PostgreSQL + evidências    │       └───────────────┘
                                           └──────────────────────────────┘
```

O resultado chega de dois jeitos: o CI envia o que já executou, ou alguém pede uma execução e o servidor
roda o motor na própria máquina. Nos dois, o que fica guardado é o mesmo `report.json`.

## Decisões

### 1. Go no núcleo, em vez de Node.js

O plano original sugeria Node.js + TypeScript. Em Go, o runner vira um binário único que não disputa
dependências com o projeto testado, e a biblioteca padrão já cobre proxy reverso, processos, concorrência
e templates HTML. A única dependência externa é o leitor de YAML.

### 2. O proxy fica fora do navegador

Interceptar requisições pelo Playwright desativa o cache HTTP, justamente uma das coisas a testar. O proxy
externo mantém a mesma origem durante toda a execução, então JavaScript em memória, `sessionStorage`,
cookies, cache e service workers atravessam a troca como em um deploy real.

A troca é um ponteiro atômico: cada requisição escolhe a versão ao chegar. O que já estava em andamento
termina na versão antiga; WebSockets abertos continuam nela.

### 3. B só sobe no checkpoint

B é **compilada** antes dos testes, mas **iniciada** apenas em `switchTo('B')`. Se subisse antes, uma
migração executada no boot alteraria o banco enquanto A ainda atende, e a falha apareceria no lugar errado.
B só recebe tráfego depois de passar no health check.

### 4. Cada execução é isolada

Cada repetição de cada transição recebe instâncias novas, um proxy novo, uma pasta de dados vazia
(`RELEASELAB_DATA_DIR`) e o hook `before_each`, onde se recria o banco de teste. A e B da mesma execução
compartilham a pasta de dados, porque em um deploy real elas compartilham o banco.

### 5. A fixture viaja dentro do binário

O runner entrega a fixture ao projeto de testes: em Node, grava `node_modules/releaselab`; em Python, põe o
pacote no `PYTHONPATH` daquela execução, sem tocar no ambiente virtual. Motor e fixture ficam na mesma
versão, e não é preciso instalar nada além do binário. Se o projeto já instalou o pacote npm, é ele que vale.
Fora do ReleaseLab a troca não faz nada: o mesmo arquivo de teste continua servindo à suíte normal.

### 6. Um driver por linguagem de teste

O cenário aponta para um arquivo. `.py` roda com pytest e pytest-playwright; o resto, com o Playwright de
Node. Os dois drivers devolvem o mesmo resultado, e dali em diante o motor não sabe em que linguagem o teste
foi escrito. A aplicação testada pode usar qualquer linguagem: o motor só precisa de um comando que a suba.

### 7. O servidor usa o motor, não o reimplementa

`releaselab-api` importa os mesmos pacotes do comando. Ao receber um relatório, recalcula o veredito com as
mesmas regras e recusa o que não confere; o HTML sai do mesmo modelo; ao executar, chama o mesmo `runner.Run`.
É um binário separado para que o driver do PostgreSQL não pese no comando que todo projeto instala.

### 8. O servidor só executa o que o operador declarou

Executar código de clientes em um servidor compartilhado é o risco a evitar. Quem opera o servidor declara,
ao subir, quais `releaselab.yml` ele pode executar. Pela API dá para escolher o projeto, as refs git e o
cenário; nunca um comando, uma imagem ou um caminho. Sem projetos declarados, o servidor só recebe resultados.

### 9. Enviar é opcional e nunca muda o veredito

`releaselab run` envia o resultado quando `RELEASELAB_SERVER_URL` e `RELEASELAB_SERVER_TOKEN` estão definidas.
O endereço não pode vir do `releaselab.yml`: um pull request poderia trocá-lo e receber o token. Screenshots,
traces e logs só vão junto com `privacy.send_evidence`. Se o servidor estiver fora do ar, sai um aviso, e o
código de saída continua sendo o da jornada.

### 10. Um contrato, três linguagens

O relatório e as respostas da API são definidos em Go. Os tipos de TypeScript e de Python são gerados a
partir deles, e um teste falha se ficarem para trás.

## Origem das versões

| Campo | Uso |
|---|---|
| `git` | branch, tag, SHA ou palavra-chave, baixado do GitHub em um worktree |
| `repo` | outro repositório (`dono/nome`); combina com `git` |
| `path` | pasta local; sem `git`, `image` ou `url`, a pasta do projeto |
| `image` | imagem Docker, publicada em uma porta livre de `127.0.0.1` |
| `url` | ambiente que você já subiu, por exemplo com Docker Compose |

Palavras-chave aceitas em `git`:

| Valor | Resolve para |
|---|---|
| `latest-release` | tag da última release publicada no GitHub |
| `base` | em pull request, o commit base; em push, o commit anterior; fora do CI, a branch padrão |
| `auto` | `latest-release`; se não houver release, `base` |

O valor resolvido vira sempre um SHA, que vai para o relatório e para o comando de reprodução.

## Classificação

Cada célula (transição × repetições) recebe um estado, e o cenário é decidido nesta ordem:

| Condição | Veredito |
|---|---|
| B-B falha | `FAIL`: regressão comum da versão nova |
| repetições divergem em qualquer célula | `FLAKY` |
| alguma célula inconclusiva | `INCONCLUSIVE` |
| A-A falha | `INCONCLUSIVE`: não há linha de base |
| A-B falha com os dois controles passando | `TRANSITION_REGRESSION` |
| A-B falha sem os dois controles | `FAIL`: não dá para atribuir à transição |
| tudo passa | `PASS` |

Uma execução é inconclusiva quando não testou o que deveria: health check ou hook falhou, o teste não
chamou `switchTo`, falhou **antes** da troca em A-B, ou mais de um teste usou `release` no mesmo cenário.
Um teste verde que nunca trocou de versão não conta como aprovação.

| Código de saída | Significado |
|---|---|
| 0 | todos os cenários passaram, ou o veredito está em `policy.allow` |
| 1 | `FAIL`, `TRANSITION_REGRESSION` ou `FLAKY` |
| 2 | erro de configuração, download ou build |
| 3 | `INCONCLUSIVE` |

## Evidências

O proxy registra método, caminho, status, versão que atendeu e tipo de recurso. O SDK acrescenta erros de
console, exceções da página e screenshots. O trace do Playwright é sempre gravado.

O relatório aponta a **primeira divergência observada**: o primeiro evento anômalo depois da troca que não
aparece nos controles. É uma correlação, e o relatório diz isso; não é uma afirmação de causa raiz.

## Segurança

- Proxy e API de controle escutam só em `127.0.0.1`; a API exige um token por execução.
- Cookies e cabeçalhos de autorização nunca são gravados. Corpos JSON só são guardados em escritas ou
  erros, limitados em tamanho e com campos sensíveis mascarados.
- **Trace e screenshots não passam por essa máscara.** Use dados sintéticos.
- Tokens do GitHub, do Actions e do servidor são removidos do ambiente de builds, servidores, hooks e testes.
- O workflow usa `pull_request`, nunca `pull_request_target`: código de fork não vê segredos.
- `releaselab.yml` executa comandos. Trate-o como código.

No servidor:

- Toda rota exige um token, guardado só como hash, com papel `read`, `write` ou `admin`.
- Cada token pertence a uma organização, e toda consulta é filtrada por ela. O que é de outra responde 404.
- Evidências são arquivos fora do banco, servidos apenas pela API e nunca interpretados como página.
- Releases vencem sozinhas depois do prazo de retenção e podem ser excluídas antes, com os arquivos.
- O endereço do banco não chega às aplicações e aos testes que o servidor executa.
- A API escuta em `127.0.0.1` por padrão. Para expor, ponha um proxy com HTTPS na frente.

## GitHub Actions

| Arquivo | Papel |
|---|---|
| `action.yml` | action composta: instala, executa, resume, publica evidências, comenta no PR |
| `.github/workflows/transition.yml` | workflow reutilizável que outros repositórios chamam |
| `.github/workflows/ci.yml` | testes deste repositório, inclusive os exemplos de ponta a ponta |
| `.github/workflows/release.yml` | binários e checksums a cada tag `v*` |

## Código

```text
cmd/releaselab/        comando: run, validate, init, sdk, upload, version
cmd/releaselab-api/    servidor: serve, token
internal/config/       YAML, padrões e validação
internal/gitsource/    resolução de refs e worktrees
internal/launcher/     drivers docker, comando, estático e url
internal/proxy/        proxy com troca de versão e linha do tempo
internal/sanitize/     máscara de dados sensíveis
internal/control/      API usada pelo SDK
internal/playwright/   execução do teste em Node ou Python e leitura do resultado
internal/runner/       orquestra a matriz
internal/verdict/      regras de classificação
internal/report/       JSON, HTML, JUnit e Markdown
internal/upload/       envio opcional do resultado ao servidor
internal/server/       API, PostgreSQL, evidências e fila de execuções
sdk/node/              pacote npm: comando, fixture e cliente
sdk/python/            pacote pip: comando, fixture e cliente
deploy/                imagem e Compose do servidor
examples/              aplicações que quebram de propósito, e suas correções
```

## Limites conhecidos

- Só a transição A→B. Rollback, réplicas mistas e múltiplas origens não são simulados.
- O proxy não imita CDN, Kubernetes nem banco distribuído.
- Um cenário é um teste. Para vários testes no mesmo arquivo, use `grep`.
- Em Python, os testes usam a API síncrona do Playwright, com `pytest-playwright`.
- O servidor executa um pedido por vez, na máquina em que está.
- Linux e macOS.

## O que não faz parte desta etapa

O painel visual. Ele tem um mock em aprovação e será um cliente da API como os outros: tudo o que o mock
mostra já sai de `/v1/overview`, `/v1/projects` e `/v1/releases`. Ficam fora, como no plano, um editor de
jornadas, a execução de código de terceiros na nuvem e integrações além do GitHub.
