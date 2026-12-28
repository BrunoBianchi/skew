---
name: check-changes
description: >-
  Confere uma mudança neste repositório do mesmo jeito que o CI: quais testes rodar para cada parte alterada,
  como preparar banco, navegador e pacotes, e o que fazer quando algo é pulado. Use antes de dizer que uma
  tarefa está pronta, antes de um commit ou push, quando o CI falhar, ou quando alguém pedir para rodar os
  testes.
---

# Conferir uma mudança

Veja o que mudou com `git status --short` e `git diff --stat main...`, e rode as linhas que se aplicam. As partes não
dependem umas das outras: rode-as ao mesmo tempo.

| Mudou | Rode |
|---|---|
| qualquer `.go` | `gofmt -l .` (não pode listar nada), `go vet ./...`, `go test -race ./...` |
| `internal/server`, `internal/api`, `cmd/releaselab-api` | também os testes com banco, abaixo |
| motor, proxy, fixture ou exemplos | também os testes de ponta a ponta, abaixo |
| `README.md`, `docs/`, textos do plugin | `go test ./docs`: campos, rotas, entradas, exemplos em YAML e links |
| `internal/api`, `internal/report` | `UPDATE=1 go test ./sdk` e confira o diff dos tipos gerados |
| `sdk/node` | `cd sdk/node && node --test` |
| `sdk/python` | `cd sdk/python && python -m mypy && PYTHONPATH=. python -m pytest -q tests` |
| `scripts/package.sh`, `sdk/` | `scripts/package.sh v0.0.1 && scripts/test-packages.sh` |
| `agent/` | em `agent`: `uv run ruff check .`, `uv run ruff format --check .`, `uv run mypy`, `uv run pytest -q` |
| `agent/skills`, `agent/agents`, `.claude-plugin` | `claude plugin validate agent --strict` e `claude plugin validate . --strict` |
| `scripts/*.sh` | `shellcheck scripts/*.sh` |
| `.github/workflows` | `actionlint`; ele ainda não conhece `job.workflow_repository` e `job.workflow_sha`, usados de propósito |

## Testes com banco

Sem a variável, eles são pulados e o resultado aparece como `ok`.

```sh
docker run --rm -d --name releaselab-teste -p 55432:5432 -e POSTGRES_PASSWORD=teste postgres:17-alpine
RELEASELAB_TEST_DATABASE_URL=postgres://postgres:teste@127.0.0.1:55432/postgres go test ./internal/server
docker stop releaselab-teste
```

Cada teste cria e apaga o próprio banco.

## Testes de ponta a ponta

Precisam de navegador. Prepare uma vez:

```sh
(cd examples && npm ci && npx playwright install chromium)
(cd examples/agenda && python3 -m venv .venv && .venv/bin/pip install -q -r requirements.txt && .venv/bin/playwright install chromium)
```

```sh
RELEASELAB_E2E=1 go test ./e2e -count=1                       # use -run para uma parte só

docker run --rm -d --name registro -p 127.0.0.1:5000:5000 registry:2
RELEASELAB_E2E=1 RELEASELAB_TEST_REGISTRY=localhost:5000 go test ./e2e -run TestCompareByDigest
docker stop registro

go build -o bin/ ./cmd/releaselab
(cd agent && RELEASELAB_BIN=$PWD/../bin/releaselab uv run pytest -q tests/test_engine.py)
```

## Antes de dizer que passou

- **Leia o que foi pulado:** `go test -v … | grep SKIP` e o `s` do pytest. Um teste pulado não conferiu nada; diga isso.
- **Mostre a prova:** o comando e a última linha da saída, não "os testes passam".
- **O CI falhou e aqui passou?** Compare as variáveis e versões em `.github/workflows/ci.yml` antes de culpar o acaso.
- O que envolve um modelo de IA (`agent/tests/live.py`, `claude plugin eval`) gasta dinheiro e não roda no CI. Pergunte
  antes de executar.
