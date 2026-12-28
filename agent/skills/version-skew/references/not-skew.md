# Quando não é version skew

O veredito já separa os casos. Procurar uma incompatibilidade entre versões onde ela não existe custa horas.

## `FAIL` com B-B falhando

A versão nova falha sozinha: é uma regressão comum. Investigue B como em qualquer teste vermelho, sem pensar em
A. Para repetir só esse lado: `releaselab run --transition B-B --scenario <id>`.

## `FAIL` sem os controles

O perfil `quick` só roda A-B. A falha pode ser da transição ou de B. Rode com `--profile release` antes de
concluir.

## `INCONCLUSIVE`

Nada foi testado, e isso não aprova nem reprova a versão. O motivo está no erro da execução:

- **"a versão não ficou pronta":** o comando de início, a porta ou o `health` estão errados, ou falta uma
  variável em `env`. A versão baixada do git não traz arquivos ignorados, como `.env`.
- **"sem chamar release.switchTo" ou "não usa a fixture release":** o teste passou sem trocar de versão.
- **falha antes da troca:** o problema está no começo da jornada, ou no estado do banco. Veja o `before_each`.
- **A-A falhando:** não há linha de base. Conserte o teste ou o ambiente antes de olhar para B.

## `FLAKY`

As repetições divergiram. Procure o que muda entre elas: dados que uma execução deixa para a outra, esperas por
tempo em vez de por estado, ordem de uma lista, relógio, rede externa. Só depois de estável o resultado diz algo
sobre a versão.

## Ruído

Um erro que também aparece em A-A ou B-B não explica a falha de A-B.
