---
name: add-skew-pattern
description: >-
  Acrescenta ou corrige um padrão de version skew na base de conhecimento do ReleaseLab, usada pelo plugin do
  Claude Code e pela busca do agente em Python. Use quando alguém relatar uma quebra entre versões que nenhum
  padrão explica, quando o agente errar ou não achar a causa de uma falha, ou ao mexer em qualquer arquivo de
  agent/skills/version-skew.
---

# Um padrão novo na base de conhecimento

A mesma referência é lida por dois leitores: o Claude Code, que a abre pela tabela do `SKILL.md`, e o agente em Python,
que a encontra por busca a partir do sintoma. Por isso o texto precisa das palavras que aparecem na falha.

## 1. Confirme que é um padrão

- Leia os que existem em `agent/skills/version-skew/references/`. Uma variação entra no arquivo que já trata da causa.
- É um padrão novo se a **causa** e a **correção** são outras, não se só o framework muda.
- Reproduza a falha com uma aplicação mínima em `examples/` ou em `agent/tests/cases.py`. Sem isso, o texto é um palpite.

## 2. Escreva a referência

Um arquivo `agent/skills/version-skew/references/<nome>.md`, até umas 60 linhas, com estas partes:

1. **Título:** o que acontece, em uma frase que uma pessoa entenda. Ele aparece no diagnóstico como o nome do padrão.
2. `## Sinais`: status HTTP e mensagens de erro literais, como saem no console, no log e nos frameworks comuns.
3. `## Por que acontece`: o encontro entre a página antiga e o servidor novo.
4. `## Correção`: onde ela alcança quem já está com a página aberta. Diga também o que não resolve.
5. `## No ReleaseLab`, só se testar o padrão exigir algo diferente de `switchTo`.

Confira cada afirmação sobre um framework na documentação ou executando. Não cite arquivos deste repositório: quem
instala o plugin não os tem.

## 3. Ligue os dois leitores

- Uma linha na tabela "Padrões" do `SKILL.md`, com o sintoma, não com o nome.
- O nome em `Pattern`, em `agent/src/releaselab_agent/schemas.py`.
- Duas ou três buscas em `agent/tests/retrieval.jsonl`, escritas como a falha aparece em um relatório e **sem copiar
  frases da referência**, senão o teste mede a cópia e não a busca.

## 4. Confira

```sh
cd agent && uv run pytest -q tests/test_knowledge.py     # a referência existe e a busca a encontra
claude plugin validate . --strict
```

Se a busca não achar o padrão, faltam no texto as palavras que a pessoa vê. Acrescente-as em "Sinais"; não ajuste o
limite do teste.

Com um modelo de verdade, e só se quem pediu aceitar o custo: crie o caso em `tests/cases.py` e rode
`uv run python tests/live.py <caso> --runs 2`.
