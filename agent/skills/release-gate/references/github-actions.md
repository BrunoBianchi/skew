# Receitas de GitHub Actions

- [Publicar uma release só depois do teste](#publicar-uma-release-só-depois-do-teste)
- [Implantar imagens Docker por digest](#implantar-imagens-docker-por-digest)
- [A aplicação precisa de mais do que Node.js e Python](#a-aplicação-precisa-de-mais-do-que-nodejs-e-python)
- [Monorepo](#monorepo)
- [Pull requests de forks](#pull-requests-de-forks)
- [De onde vem a versão A](#de-onde-vem-a-versão-a)
- [Quando o workflow falha](#quando-o-workflow-falha)

## Publicar uma release só depois do teste

O evento é a tag. A release só é criada se o teste passar:

```yaml
on:
  push:
    tags: ['v*']

permissions:
  contents: read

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

## Implantar imagens Docker por digest

O que foi testado e o que vai ao ar precisam ser o mesmo artefato. A imagem é construída uma vez, e os outros jobs
usam o digest dela:

```yaml
env:
  IMAGEM: ghcr.io/dono/loja

jobs:
  imagem:
    runs-on: ubuntu-latest
    permissions: { contents: read, packages: write }
    outputs:
      ref: ${{ steps.push.outputs.ref }} # ghcr.io/dono/loja@sha256:…
    steps:
      - uses: actions/checkout@v6
      - run: echo "$TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
        env: { TOKEN: '${{ github.token }}' }
      - id: push
        run: |
          docker build -t "$IMAGEM:$GITHUB_SHA" .
          docker push "$IMAGEM:$GITHUB_SHA"
          echo "ref=$(docker inspect --format '{{index .RepoDigests 0}}' "$IMAGEM:$GITHUB_SHA")" >> "$GITHUB_OUTPUT"

  transicao:
    needs: imagem
    runs-on: ubuntu-latest
    permissions: { contents: read, packages: read, pull-requests: write }
    steps:
      - uses: actions/checkout@v6
      - run: echo "$TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
        env: { TOKEN: '${{ github.token }}' }
      - run: npm ci && npx playwright install --with-deps chromium
      - uses: BrunoBianchi/skew@main
        with:
          profile: release
          image-a: ${{ vars.IMAGEM_EM_PRODUCAO }}
          image-b: ${{ needs.imagem.outputs.ref }}

  publicar:
    needs: [imagem, transicao]
    runs-on: ubuntu-latest
    environment: production
    steps:
      - uses: actions/checkout@v6
      - run: ./deploy.sh "$REF"
        env: { REF: '${{ needs.imagem.outputs.ref }}' }
```

Atualize a variável `IMAGEM_EM_PRODUCAO` só depois que o deploy terminar com sucesso. Uma versão que não chegou ao ar não é a
versão em uso.

## A aplicação precisa de mais do que Node.js e Python

Monte o job e use a action direto: serviços, outra linguagem, um comando de preparação.

```yaml
jobs:
  transicao:
    runs-on: ubuntu-latest
    permissions: { contents: read, deployments: read, pull-requests: write }
    services:
      db:
        image: postgres:17-alpine
        env: { POSTGRES_PASSWORD: teste }
        ports: ['5432:5432']
        options: --health-cmd pg_isready --health-interval 2s --health-retries 20
    steps:
      - uses: actions/checkout@v6
        with: { persist-credentials: false }
      - uses: actions/setup-node@v6
        with: { node-version: 22 }
      - run: npm ci && npx playwright install --with-deps chromium
      - uses: BrunoBianchi/skew@main
        with: { profile: release }
```

## Monorepo

```yaml
    with:
      config: apps/web/releaselab.yml
      tests-directory: apps/web
```

Com mais de uma aplicação, chame o workflow uma vez para cada uma e dê a cada chamada um `artifact-name` diferente.

## Pull requests de forks

Rodam com o token somente leitura e sem segredos, como devem. O teste funciona; o comentário no pull request e o
envio ao servidor são pulados. Não troque para `pull_request_target`.

## De onde vem a versão A

`git: auto` procura, nesta ordem: o último deploy com sucesso no ambiente `production`, a última release, a base do
pull request. A permissão `deployments: read` é o que permite a primeira. O relatório diz qual foi usada; confira.

Se a produção não é registrada no GitHub, informe a versão: `a: v2.3.0`, ou `a: deployed:nome-do-ambiente`.

## Quando o workflow falha

| Saída | O que houve | O que fazer |
|---|---|---|
| 1 | a versão foi reprovada | leia o comentário no pull request ou o relatório anexado |
| 2 | não foi possível testar | corrija a configuração ou o ambiente; repetir sem mudar nada não ajuda |
| 3 | o ReleaseLab falhou | relate com o registro do job |

Quando a falha é de infraestrutura (rede, registro de pacotes), repita só o job que falhou.
