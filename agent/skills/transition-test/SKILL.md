---
name: transition-test
description: >-
  Cria, ajusta e executa testes de transição com o ReleaseLab: abre a versão em uso em um navegador real, troca
  o servidor pela nova no meio da jornada, sem recarregar a aba, e confere se ela termina. Use sempre que
  alguém quiser saber se um deploy, uma release, uma migração ou uma mudança de API vai quebrar quem está com a
  aplicação aberta; pedir para instalar ou configurar o ReleaseLab; mexer em releaselab.yml, switchTo,
  switch_to ou readOnlyProbe; ou pedir um teste de Playwright que atravesse um deploy, mesmo sem dizer "version
  skew" ou "ReleaseLab".
---

# Teste de transição

O ReleaseLab sobe duas versões da aplicação e executa a mesma jornada três vezes:

| Transição | O que acontece | Para que serve |
|---|---|---|
| A-A | tudo na versão em uso | prova que a jornada funciona hoje |
| B-B | tudo na versão nova | prova que ela funciona na nova |
| A-B | começa em A, o servidor vira B, a aba continua aberta | é o que acontece com as pessoas no deploy |

Se só A-B falha, a culpa é da troca. Sem os dois controles, não daria para saber.

## Passo a passo

1. **Veja se o comando existe:** `releaselab version`. Se não, instale com
   `go install github.com/BrunoBianchi/skew/cmd/releaselab@latest` ou pelo pacote `releaselab` de Python ou de
   Node.js que o projeto já tiver.
2. **Crie os arquivos** com `releaselab init`, na raiz do repositório. Ele não altera arquivos existentes. Se já
   houver um `releaselab.yml`, trabalhe nele.
3. **Diga como a aplicação sobe.** Leia o `package.json`, o `Dockerfile`, o README e o CI do projeto em vez de
   adivinhar: o comando que sobe em produção é o que interessa, não o servidor de desenvolvimento, que
   recarrega a página sozinho e esconde o problema. Campos em [config.md](references/config.md).
4. **Escolha a jornada e o ponto da troca** com [journeys.md](references/journeys.md). É a decisão que mais
   importa: um teste que troca de versão antes de haver algo a perder passa sempre e não prova nada.
5. **Escreva o teste** na linguagem que o projeto já usa: [playwright.md](references/playwright.md) para
   TypeScript ou JavaScript, [pytest.md](references/pytest.md) para Python. Se já houver um teste da jornada,
   acrescente a troca nele em vez de criar outro.
6. **Confira sem executar:** `releaselab validate`.
7. **Execute:** `releaselab run --scenario <id>`. Demora o tempo de compilar as duas versões e percorrer a
   jornada três vezes.
8. **Leia o resultado** e aja conforme a tabela abaixo.

Se as ferramentas do ReleaseLab estiverem disponíveis pelo MCP (`run_transition_test`, `get_run_result`,
`get_failure_evidence`), use-as no lugar do comando: elas devolvem a evidência já resumida e mascarada.

## O que fazer com cada resultado

| Veredito | Significado | Próximo passo |
|---|---|---|
| `PASS` | a jornada termina em todas as transições | leia os avisos: um `PASS` sem nenhuma requisição depois da troca não testou o deploy |
| `TRANSITION_REGRESSION` | cada versão funciona, a troca quebra | é version skew: use a skill `version-skew` |
| `FAIL` | a versão nova falha sozinha, ou faltam os controles | corrija B como em qualquer teste vermelho |
| `FLAKY` | as repetições divergiram | estabilize o teste ou os dados antes de concluir algo |
| `INCONCLUSIVE` | nada foi testado | o erro diz o que falta; corrija e rode de novo |

O código de saída é 0 só quando a entrega está liberada; 1 reprova, 2 é inconclusivo ou erro de configuração,
3 é falha interna do ReleaseLab. Um resultado inconclusivo não aprova nada: diga isso a quem pediu, em vez de
relatar como sucesso.

O relatório fica em `.releaselab/report/`. `report.html` é para pessoas; `report.json` tem a linha do tempo de
cada execução.

## Cuidados

- **Dados de teste, nunca de produção.** A jornada grava de verdade: banco, credenciais e serviços externos
  precisam ser de teste.
- **Comece do mesmo ponto.** As três execuções só são comparáveis se o banco estiver igual no início de cada
  uma. Use `before_each` ou a pasta `RELEASELAB_DATA_DIR`.
- **Não ajuste o teste para passar.** Quando ele falha em A-B, está mostrando o que a pessoa vai sofrer.
- **Só a versão publicada conta como A.** Comparar com a `main` esconde o que ainda não foi ao ar.
