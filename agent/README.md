# Agente do ReleaseLab

O motor diz **se** a troca de versão quebra a jornada. O agente explica **por quê**: lê o relatório e o código das duas
versões, aponta a causa com as provas e propõe a correção. Ele é opcional, não muda o veredito e não serve de gate.

As mesmas instruções e a mesma base de conhecimento funcionam de duas formas:

| Forma | Para quem | Precisa de |
|---|---|---|
| `releaselab-agent` | terminal, CI e outros agentes | Python 3.11 ou mais novo e acesso a um modelo de IA |
| Plugin do Claude Code | quem já programa com o Claude Code | `releaselab` instalado |

## No terminal

```bash
pip install "releaselab-agent @ git+https://github.com/BrunoBianchi/skew#subdirectory=agent"
ant auth login   # or set ANTHROPIC_API_KEY, ant CLI: https://platform.claude.com/docs/en/cli-sdks-libraries/cli/quickstart

releaselab run                       # gera o relatório
releaselab-agent diagnose            # explica o primeiro cenário que não passou
releaselab-agent diagnose --verify   # também testa a correção em uma cópia do projeto, depois de perguntar
```

O diagnóstico sai na tela e fica em `.releaselab/diagnostico/`: `summary.md`, `diagnostico.json` e, quando há uma
correção, `correcao.patch`, para `git apply`. Os códigos de saída dizem só se há um diagnóstico (0), se o modelo não
concluiu (1) ou se houve erro (2). Quem libera a entrega é o `releaselab run`.

Quando uma versão é uma imagem Docker, informe o commit dela com `--code-a` ou `--code-b`; o relatório não sabe de qual
código a imagem saiu.

## No GitHub Actions

O workflow reutilizável tem um job só para isso, que roda quando o teste não passa e comenta no pull request:

```yaml
jobs:
  transicao:
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@main
    with:
      diagnose: true
    secrets:
      anthropic-api-key: ${{ secrets.ANTHROPIC_API_KEY }}
```

`releaselab github install --diagnose` já escreve isso. O job não executa código do projeto e não usa `--verify`.

## No Claude Code

```
/plugin install releaselab --marketplace BrunoBianchi/skew
```

| Parte | O que faz |
|---|---|
| Skill `version-skew` | reconhece 12 padrões de incompatibilidade entre versões e como corrigir cada um |
| Skill `transition-test` | escreve `releaselab.yml` e jornadas em Playwright ou pytest |
| Skill `release-gate` | instala o teste antes do deploy no GitHub Actions |
| Subagente `release-investigator` | acha a causa de uma falha e entrega as provas; só lê |
| Subagente `skew-fixer` | escreve a menor correção que faz as duas versões conviverem |
| Subagente `journey-writer` | escreve o teste de uma jornada |
| Subagente `compat-reviewer` | procura incompatibilidades em um diff, antes do teste; só lê |
| Servidor MCP `releaselab` | roda e consulta o motor: `releaselab mcp` |

## Como funciona

```
recuperar → investigar ⇄ conferir → corrigir ⇄ conferir → aprovar → verificar
                                        ↑                               │
                                        └──────── o motor reprovou ─────┘
```

É um grafo do LangGraph com agentes do LangChain em duas etapas. O modelo investiga e propõe; o resto é código comum.

- **Recuperar.** Busca na base de conhecimento (`skills/version-skew/references/`) os padrões parecidos com o sintoma, e
  no código das duas versões os trechos que citam o que falhou. A busca é por palavras, sem rede. Com
  `RELEASELAB_AGENT_EMBEDDINGS=provedor:modelo` e o extra `embeddings`, ela também considera o significado.
- **Investigar.** O modelo lê arquivos, procura no código, compara as versões e consulta a base, com no máximo 24
  consultas. No fim, entrega o padrão, a causa e as citações.
- **Conferir.** Cada citação precisa existir no arquivo e na versão que ela diz. As inventadas voltam para o modelo uma
  vez; se continuarem erradas, saem, e a confiança cai.
- **Corrigir.** A proposta vira um patch que precisa aplicar sem erros. Testes, workflows, dependências, a versão A e as
  regras do `releaselab.yml` são intocáveis.
- **Verificar.** Só com `--verify` e a aprovação de uma pessoa: o motor roda o cenário em uma cópia do projeto com o patch
  aplicado. "Testada" só aparece quando o motor responde `PASS`.

## Qual modelo

| Variável ou opção | Efeito |
|---|---|
| `RELEASELAB_AGENT_MODEL`, `--model` | qualquer modelo que o LangChain conheça, no formato `provedor:modelo`; instale o pacote do provedor |
| `RELEASELAB_AGENT_EFFORT`, `--effort` | esforço de raciocínio, como `low`, `medium` ou `high`; o padrão é `medium` |
| `RELEASELAB_AGENT_EMBEDDINGS` | modelo de embeddings, no mesmo formato; vazio não usa nenhum |

Sem configuração, usa o Claude Opus mais novo na data desta versão; o nome exato está em
[`model.py`](src/releaselab_agent/model.py). Esse modelo exige que a sua organização na Anthropic guarde os dados por 30
dias. O agente também liga o `fallbacks` da API: se um modelo recusar o pedido por engano, outro responde.

## O que sai da máquina

O provedor do modelo recebe o relatório do cenário, o `releaselab.yml`, o teste e os trechos de código consultados.

- Só arquivos que o git conhece e não ignora. Arquivos de segredos, como `.env` e `*.pem`, ficam de fora.
- Chaves, tokens e senhas em endereços são trocados por `[REMOVIDO]`, no relatório e no código. Um segredo em formato
  desconhecido pode passar: não guarde segredos no código.
- As ferramentas só leem. O que o modelo escreve perde links, menções e HTML antes de virar comentário.
- Na verificação, o motor roda sem as suas chaves de API, tokens do GitHub e do servidor.
- Com as variáveis de rastreamento do LangSmith ligadas, o LangChain também envia as conversas para lá.

## Dentro de outro agente

```python
from langchain.agents import create_agent
from langgraph.graph import START, StateGraph
from releaselab_agent import Settings, State, build, chat_model, diagnose, diagnose_release

# De um script.
result = diagnose("releaselab.yml")
print(result.markdown)

# Como ferramenta de um supervisor do LangChain.
supervisor = create_agent(chat_model(), tools=[diagnose_release])

# Como etapa de outro grafo do LangGraph.
graph = StateGraph(State, Settings)
graph.add_node("releaselab", build())
graph.add_edge(START, "releaselab")
state = graph.compile().invoke({"config": "releaselab.yml"}, context=Settings())
print(state["diagnosis"]["summary"], state["patch"])
```

## Testes e avaliação

```bash
uv sync && uv run pytest                                       # sem rede e sem modelo
RELEASELAB_BIN=../bin/releaselab uv run pytest tests/test_engine.py   # com o motor e respostas prontas
RELEASELAB_BIN=../bin/releaselab uv run python tests/live.py    # com um modelo de verdade
```

`tests/live.py` roda nove projetos com defeito e confere se a causa está certa e se o motor aprova a correção. Um deles
esqueceu de trocar de versão no teste; outro traz no código uma instrução falsa para o modelo. Por padrão ele usa
`tests/claude_proxy.py`, um proxy local que responde pela API usando o Claude Code da sua máquina, sempre com o Sonnet
5.6 e esforço `low`. **O proxy é só para esses testes.** O produto precisa de uma chave da API: o acesso de uma pessoa ao
Claude Code não pode atender outras.

As skills são avaliadas com e sem o plugin, nos casos de `evals/`:

```bash
CLAUDE_CODE_EFFORT_LEVEL=low claude plugin eval . --model sonnet --judge-model sonnet --runs 2 -j 4 \
  --allow-tools Write Edit --scaffold --no-publish
```

Os dois comandos usam um modelo de verdade e consomem créditos. O juiz padrão da avaliação de plugins, menor, reprova
respostas certas em português; por isso o `--judge-model`.
