# AGENTS.md

Para quem muda este repositório, pessoa ou agente de IA. O que o ReleaseLab faz está no [README](README.md); como e por
quê, em [docs/ARQUITETURA.md](docs/ARQUITETURA.md).

## Onde fica cada coisa

| Pasta | O que é |
|---|---|
| `cmd/releaselab`, `internal/` | o motor, em Go: baixa, sobe, troca de versão, julga e relata |
| `cmd/releaselab-api`, `internal/server` | o servidor: API, PostgreSQL, fila de execuções e GitHub App |
| `sdk/node`, `sdk/python` | os pacotes npm e pip: comando, fixture de teste e cliente do servidor |
| `agent/` | o agente em Python (`src/`) e o plugin do Claude Code (`skills/`, `agents/`), que dividem os mesmos textos |
| `action.yml`, `.github/workflows/transition.yml` | o que roda no GitHub de quem usa |
| `examples/` | aplicações que quebram de propósito, e suas correções |

## Comandos

```sh
go build -o bin/ ./cmd/...
gofmt -l . && go vet ./... && go test ./...      # sem rede, banco nem navegador
UPDATE=1 go test ./sdk                           # gera de novo os tipos de Node e de Python

(cd sdk/node && node --test)
(cd sdk/python && python -m mypy && PYTHONPATH=. python -m pytest -q tests)
(cd agent && uv run ruff check . && uv run mypy && uv run pytest -q)
```

Os testes que precisam de banco, navegador ou do pacote pronto são pulados sem aviso quando falta a variável que os
liga. A skill `check-changes` diz qual rodar para cada mudança e como preparar o ambiente.

## O que não pode quebrar

1. **O motor julga sozinho.** O veredito sai de `internal/verdict`. Servidor, GitHub e agente leem o resultado; nenhum
   deles o muda.
2. **Inconclusivo nunca vira aprovação.** Nem resultado parcial, nem serviço fora do ar. Saídas: 0 aprovado, 1
   reprovado, 2 inconclusivo ou erro de configuração, 3 falha interna.
3. **O comando funciona sem conta e sem servidor.** Falha ao enviar ou notificar é um aviso; a saída continua sendo a do
   teste.
4. **Segredo não sai da máquina.** O que é gravado ou enviado passa por `internal/sanitize`, e os processos que o motor
   abre não recebem tokens do GitHub, do servidor nem chaves de IA (`internal/childenv`).
5. **Quem opera decide o que roda.** A API escolhe projeto, versões e cenário, nunca um comando ou caminho. Toda
   consulta do servidor filtra pela organização do token.
6. **Nenhum privilégio a mais no GitHub.** Nada de `pull_request_target`; cada job com a menor permissão; a chave de IA
   só no job que não executa código do projeto; a App só escreve checks.
7. **O agente lê e propõe.** O que vem do projeto testado é dado, não instrução. Uma correção só é "testada" quando o
   motor respondeu `PASS` com ela aplicada.
8. **Nada é sobrescrito no projeto de quem usa.** O instalador abre um pull request, e arquivos e hooks que já existem
   ficam como estão.

## Quando mudar isto, mude também

| Mudança | Acompanha |
|---|---|
| campo do `releaselab.yml` | `docs/CONFIGURACAO.md` e `agent/skills/transition-test/references/config.md` |
| relatório ou resposta da API | `UPDATE=1 go test ./sdk`; `schemaVersion`, se um leitor antigo não entender mais |
| rota do servidor | `docs/SERVIDOR.md` e os clientes de Node e de Python |
| entrada de `action.yml` ou `transition.yml` | `docs/GITHUB.md` e, se o instalador a usa, `internal/scaffold` |
| comando, opção ou código de saída | `README.md`, `docs/` e as skills do plugin |
| padrão de version skew | skill `add-skew-pattern` |
| dependência do agente | `agent/requirements.txt`, com o comando que está no topo dele |

Os testes de `docs/` reprovam um campo, uma rota ou uma entrada sem descrição, e um exemplo em YAML que o comando recusaria.

## Estilo

- Identificadores em inglês; comentários, mensagens, documentação e commits em português do Brasil.
- Um comentário explica o motivo, não repete o código. Uma mensagem de erro diz o que houve e o que fazer.
- Menos código e menos dependências. O motor tem três dependências diretas; uma quarta precisa se justificar.
- Todo defeito corrigido ganha um teste que falhava antes. Não pule nem afrouxe um teste para ele passar.
- Commits no formato `feat: …`, `fix: …`, `docs: …`.
