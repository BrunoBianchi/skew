# No GitHub

O teste roda sozinho no repositório da sua aplicação, com ou sem servidor. Este guia instala a automação, faz a
publicação esperar por ela e, se você quiser, leva o resultado a um check próprio.

- [Instalar](#instalar)
- [Quando roda](#quando-roda)
- [Publicar só depois do teste](#publicar-só-depois-do-teste)
- [Exigir o teste no merge](#exigir-o-teste-no-merge)
- [De onde vem a versão em uso](#de-onde-vem-a-versão-em-uso)
- [Entradas](#entradas)
- [Segurança](#segurança)
- [Guardar os resultados no servidor](#guardar-os-resultados-no-servidor)
- [A GitHub App](#a-github-app)
- [Quando falha](#quando-falha)
- [Desinstalar](#desinstalar)

## Instalar

Na pasta da aplicação, dentro de um clone do repositório:

```sh
releaselab github install --dry-run   # mostra os arquivos e o pull request, sem enviar nada
releaselab github install
```

O comando descobre se o projeto usa Node.js ou Python, como ele sobe e quais jobs publicam. Depois de você confirmar,
envia uma branch e abre um pull request com:

| Arquivo | Para quê |
|---|---|
| `releaselab.yml` | como a aplicação sobe e quais jornadas testar |
| um teste de exemplo | o começo da sua jornada mais importante |
| `.github/workflows/releaselab.yml` | roda o teste |

Nada muda na sua branch atual nem na pasta em que você está. Um arquivo que já existe no repositório fica como está, e um
`releaselab.yml` que você preparou e ainda não enviou vai no lugar do modelo. Rodar de novo devolve o pull request que
já existe.

| Opção | O que faz |
|---|---|
| `--tests node\|python` | escolhe a linguagem dos testes |
| `--diagnose` | liga o [agente de IA](../agent/README.md) que explica as falhas; exige o segredo `ANTHROPIC_API_KEY` |
| `--claude` | recomenda o plugin do Claude Code a quem abrir o projeto |
| `--tool-ref v1.0.0` | fixa a versão do ReleaseLab; o padrão, `main`, acompanha as novidades |
| `--branch nome` | muda a branch que leva a mudança |
| `--yes` | não pede confirmação |

O envio usa a sua credencial do git, que precisa poder criar workflows (`gh auth refresh -s workflow`). Sem um token para
abrir o pull request, o comando mostra o endereço em que você o abre com um clique.

## Quando roda

| Evento | O que é comparado |
|---|---|
| pull request e merge queue | a versão em uso e a mudança |
| tag `v*` | a versão em uso e a tag |
| release publicada | a versão que estava em uso antes dela e a release |
| execução manual | o que você informar em `a` e `b` |

O evento de release acontece **depois** da publicação: ele registra o resultado, mas não a impede. O que impede é a
próxima seção.

## Publicar só depois do teste

O teste só segura a entrega se o job que publica depender dele. No workflow que publica:

```yaml
on:
  push:
    tags: ['v*']

jobs:
  transicao:
    permissions: { contents: read, deployments: read, pull-requests: write }
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@main
    with:
      profile: release

  publicar:
    needs: transicao
    runs-on: ubuntu-latest
    environment: production
    permissions: { contents: write }
    steps:
      - uses: actions/checkout@v6
      - run: ./scripts/deploy.sh
      - run: gh release create "$GITHUB_REF_NAME" --generate-notes
        env: { GH_TOKEN: '${{ github.token }}' }
```

`needs` basta: com o teste reprovado ou inconclusivo, `publicar` não começa. Não use `if: always()` nem
`continue-on-error` nesse caminho.

As credenciais de produção ficam só no job que publica. Com imagens Docker, construa uma vez e use o mesmo digest no
teste e no deploy; a [receita completa](../agent/skills/release-gate/references/github-actions.md) está com as skills do
plugin.

## Exigir o teste no merge

Em **Settings → Rules → Rulesets**, crie uma regra para a branch principal com *Require status checks to pass* e o check
`transicao / transicao`. Precisa ser administrador do repositório. Os nomes dos menus são os do GitHub em inglês e podem
mudar.

## De onde vem a versão em uso

Comparar com o último commit da branch principal seria um erro: ele pode nunca ter ido ao ar. `git: auto` procura, nesta
ordem:

1. o último deploy com sucesso no ambiente `production`;
2. a última release publicada;
3. a base do pull request, ou o commit anterior.

A primeira opção é a certa. Ela funciona quando o job que publica declara `environment: production`, como no exemplo: o
GitHub registra o deploy, e só um que terminou bem passa a ser a referência. O relatório diz qual versão foi usada.

Se a sua produção não é registrada no GitHub, informe a versão: `a: v2.3.0`, ou `a: deployed:nome-do-ambiente`.

## Entradas

Do workflow `BrunoBianchi/skew/.github/workflows/transition.yml` e da action `BrunoBianchi/skew`. Use o workflow quando
Node.js e Python bastam; use a action no seu próprio job quando a aplicação precisa de um banco, de outra linguagem ou de
preparação.

| Entrada | Workflow | Action | Descrição |
|---|---|---|---|
| `config` | ✓ | ✓ | caminho do `releaselab.yml` |
| `a`, `b` | ✓ | ✓ | versões, no lugar das que estão na configuração |
| `image-a`, `image-b` | | ✓ | imagens Docker, de preferência com digest |
| `profile` | ✓ | ✓ | `quick`, `release` ou um perfil seu |
| `scenario` | | ✓ | executa um cenário só; o resultado é parcial e não aprova uma release |
| `repeat` | ✓ | ✓ | repetições de cada transição |
| `comment` | | ✓ | `false` para não comentar no pull request |
| `artifact-name` | ✓ | ✓ | nome do relatório anexado; use um para cada chamada no mesmo workflow |
| `node-version`, `python-version` | ✓ | | versões usadas pelos testes |
| `tests-directory` | ✓ | | pasta com as dependências dos testes |
| `install-command` | ✓ | | comando que as instala, se o padrão não servir |
| `diagnose`, `diagnose-model` | ✓ | | explicação das falhas por IA |
| `github-token` | | ✓ | o padrão é o token do job |
| `server-url`, `server-token` | ✓ | ✓ | [servidor](SERVIDOR.md); no workflow, o token é um segredo |

O segredo `anthropic-api-key`, do workflow, só é lido com `diagnose: true`. As saídas são `verdict` e `approved`, e a
action tem também `report`, a pasta do relatório.

## Segurança

- **Um pull request é código de outra pessoa.** Os workflows usam `pull_request`, nunca `pull_request_target`, com o
  token de menor permissão. Use os runners do GitHub, que são descartados no fim; não rode pull requests de forks em uma
  máquina sua que fique ligada.
- **Um fork não recebe segredos.** O teste roda; o comentário, o envio ao servidor e o diagnóstico são pulados.
- **A aplicação testada não vê tokens.** O ReleaseLab tira do ambiente os do GitHub, do servidor e dos provedores de IA
  antes de abrir qualquer processo do projeto.
- **O diagnóstico roda em outro job**, que tem a chave de IA e não executa nada do projeto.
- Trace e screenshots anexados mostram o que a aplicação mostrar. Use dados fictícios.

## Guardar os resultados no servidor

Com um [servidor](SERVIDOR.md) no ar, crie em **Settings → Secrets and variables → Actions**:

- a variável `RELEASELAB_SERVER_URL`, com o endereço em `https://`;
- o segredo `RELEASELAB_SERVER_TOKEN`, com um token de papel `write`.

O workflow instalado já os lê. Com o servidor fora do ar, o teste decide do mesmo jeito e o envio vira um aviso.

## A GitHub App

É opcional. O workflow já mostra um check; a App acrescenta outro, chamado `ReleaseLab`, com o resumo, o link do
relatório e o botão de repetir. Ela pede só duas permissões: escrever checks e ler pull requests. Não lê código, não
implanta nada e não executa workflows.

1. Quem opera o servidor gera o endereço de criação, já com as permissões marcadas:

   ```sh
   releaselab-api github app --public-url https://releaselab.empresa.com --owner empresa
   ```

2. Abra o endereço, preencha o *Webhook secret* com um valor aleatório (`openssl rand -hex 32`) e crie a App.
3. Gere uma chave privada e instale a App **só nos repositórios que vai usar**.
4. Suba o servidor com `RELEASELAB_GITHUB_APP_ID`, `RELEASELAB_GITHUB_APP_KEY` (a chave ou o caminho do `.pem`) e
   `RELEASELAB_GITHUB_WEBHOOK_SECRET`.
5. Ligue cada repositório ao projeto dele, com o nome que está no `releaselab.yml`:

   ```sh
   releaselab-api github link --org empresa --project loja --repo empresa/loja
   ```

| O que aconteceu no teste | Check |
|---|---|
| aprovado | verde |
| aprovado com ressalva pela política, ou execução parcial | neutro |
| reprovado, inconclusivo ou sem resultado | vermelho |
| pull request de um fork | pede ação: confira a execução do workflow |

**Repetir.** *Re-run* no check põe o teste na fila do servidor, se ele foi [autorizado a executar o
projeto](SERVIDOR.md#executar-no-próprio-servidor). Senão, o check explica como repetir pelo workflow. Cada repetição é um
check novo no mesmo commit; o resultado anterior continua no histórico.

**Trocar a chave ou o segredo.** Gere outra chave na página da App, atualize a variável, reinicie o servidor e só então
apague a antiga. Para o segredo do webhook, troque nos dois lados; os eventos do intervalo são recusados e podem ser
reenviados em *Advanced → Recent Deliveries*.

**Suspender ou desinstalar.** O servidor para de escrever checks na hora, e os resultados guardados continuam lá até o
prazo de retenção. Depois de reinstalar, execute `github link` de novo.

## Quando falha

| Saída | O que houve | O que fazer |
|---|---|---|
| 1 | a versão foi reprovada | leia o comentário do pull request ou o relatório anexado à execução |
| 2 | não foi possível testar, ou o resultado é inconclusivo | corrija a configuração ou o ambiente; repetir sem mudar nada não ajuda |
| 3 | o ReleaseLab falhou | [relate](https://github.com/BrunoBianchi/skew/issues) com o registro do job |

Em falha de rede ou de um registro de pacotes, repita só o job que falhou. Para investigar na sua máquina, baixe o
relatório anexado e rode `releaselab reproduce --report <pasta>`: ele repete as mesmas versões.

## Desinstalar

Apague os arquivos que o pull request criou e o job `transicao` de onde você o acrescentou. Se usou o servidor, apague a
variável e o segredo, revogue o token com `releaselab-api token revoke` e desinstale a App.
