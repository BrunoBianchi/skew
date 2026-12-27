# Arquitetura do ReleaseLab

O ReleaseLab responde a uma pergunta: **quem estava com a aplicação aberta sobrevive ao próximo deploy?**
Ele abre a versão A em um navegador real, executa uma jornada, troca o servidor para a versão B no meio
dela, sem recarregar a aba, e verifica se a jornada termina como esperado.

O núcleo é um único binário em Go. A única parte em JavaScript é um SDK fino, porque os testes de
navegador que as equipes já têm são escritos com Playwright em TypeScript, e reaproveitá-los é requisito.

## Visão geral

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
│   ├── playwright   executa o teste existente e lê o resultado                      │
│   ├── verdict      compara A-A, B-B e A-B e classifica                             │
│   └── report       JSON, HTML, JUnit e Markdown                                    │
│                                                                                    │
│   Chromium ──> proxy (http://localhost:PORTA) ──> A   (antes do checkpoint)        │
│       ^                                      └──> B   (depois do checkpoint)       │
│       │                                                                            │
│   teste Playwright + SDK ──── release.switchTo('B') ───> control                   │
└────────────────────────────────────────────────────────────────────────────────────┘
```

Nada sai da máquina: não há conta, upload nem telemetria. As únicas conexões externas são as que o
próprio projeto pede (`git fetch`, `docker pull`, `npm ci`).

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

### 5. O SDK viaja dentro do binário

O runner grava o SDK em `node_modules/@releaselab/playwright` do projeto de testes. CLI e SDK nunca ficam
em versões diferentes, e não é preciso publicar nem baixar um pacote npm. Fora do ReleaseLab,
`release.switchTo()` não faz nada: o mesmo arquivo de teste continua servindo à suíte normal.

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
- Tokens do GitHub e do Actions são removidos do ambiente de builds, servidores, hooks e testes.
- O workflow usa `pull_request`, nunca `pull_request_target`: código de fork não vê segredos.
- `releaselab.yml` executa comandos. Trate-o como código.

## GitHub Actions

| Arquivo | Papel |
|---|---|
| `action.yml` | action composta: instala, executa, resume, publica evidências, comenta no PR |
| `.github/workflows/transition.yml` | workflow reutilizável que outros repositórios chamam |
| `.github/workflows/ci.yml` | testes deste repositório, inclusive os exemplos de ponta a ponta |
| `.github/workflows/release.yml` | binários e checksums a cada tag `v*` |

## Código

```text
cmd/releaselab/        CLI: run, validate, init, sdk, version
internal/config/       YAML, padrões e validação
internal/gitsource/    resolução de refs e worktrees
internal/launcher/     drivers docker, comando, estático e url
internal/proxy/        proxy com troca de versão e linha do tempo
internal/sanitize/     máscara de dados sensíveis
internal/control/      API usada pelo SDK
internal/playwright/   execução do teste e leitura do resultado
internal/runner/       orquestra a matriz
internal/verdict/      regras de classificação
internal/report/       JSON, HTML, JUnit e Markdown
sdk/                   fixture Playwright, embutida no binário
examples/              aplicações que quebram de propósito, e suas correções
```

## Limites conhecidos

- Só a transição A→B. Rollback, réplicas mistas e múltiplas origens não são simulados.
- O proxy não imita CDN, Kubernetes nem banco distribuído.
- Um cenário é um teste. Para vários testes no mesmo arquivo, use `grep`.
- Linux e macOS.

## O que não faz parte desta etapa

O plano condiciona a API, o banco e o painel ao resultado dos pilotos, então eles não foram construídos.
O ponto de encaixe já existe: `report.json` tem `schemaVersion` e contém tudo o que um painel precisaria.
Se os pilotos validarem o produto, a API entra como `cmd/releaselab-api` em Go com PostgreSQL, recebendo
esse arquivo por um comando opcional de upload, sem mudar o runner.
