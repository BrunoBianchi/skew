---
name: release-gate
description: >-
  Automatiza no GitHub a verificação de cada release e impede que uma versão que quebra quem está com a página
  aberta vá ao ar: instala o workflow do ReleaseLab no repositório, faz o job de publicação ou de deploy esperar
  pelo teste, exige o check no merge e liga o servidor. Use quando alguém pedir para automatizar o ReleaseLab,
  testar toda release, tag ou pull request, bloquear um deploy ou merge que quebre usuários, configurar GitHub
  Actions para isso, ou ligar o servidor e a GitHub App.
---

# Teste em toda release, antes de publicar

O teste só protege alguém se o job que publica depender dele. Um workflow que roda ao lado do deploy apenas
conta, depois, o que já quebrou.

## 1. Instale a automação

Primeiro mostre o que vai mudar, sem enviar nada:

```sh
releaselab github install --dry-run
```

O comando descobre como o projeto compila, sobe e testa, e lista os arquivos: `releaselab.yml`, um teste de exemplo
e `.github/workflows/releaselab.yml`. Sem `--dry-run`, ele cria uma branch, envia os arquivos e abre um pull request
no repositório da pessoa, com a conta dela. Isso é visível para a equipe: mostre a prévia e peça autorização antes.

O workflow roda em cada pull request, na merge queue, em cada tag `v*`, em cada release e sob demanda. Opções úteis:
`--tests python|node`, `--dir <pasta da aplicação>` em monorepos, `--tool-ref <tag>` para fixar a versão da
ferramenta, `--claude` para recomendar este plugin à equipe e `--diagnose` para ligar o agente que explica as falhas.

Depois, ajuste o `releaselab.yml` e a jornada de exemplo com a skill `transition-test`, até o teste passar no próprio
pull request.

## 2. Faça a publicação esperar

No workflow que publica ou implanta, acrescente o teste e o `needs`. Esse arquivo é da equipe: proponha a mudança e
explique, em vez de reescrevê-lo.

```yaml
jobs:
  transicao:
    permissions: { contents: read, deployments: read, pull-requests: write }
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@main
    with:
      profile: release

  publicar:
    needs: transicao
    environment: production
    # os passos que já existiam continuam aqui
```

- `needs` basta: se o teste reprova ou é inconclusivo, o job seguinte não começa. Não acrescente `if: always()` nem
  `continue-on-error`, que transformam a reprovação em aprovação.
- `environment` registra o deploy no GitHub. É assim que, na próxima vez, `git: auto` sabe qual versão está no ar.
- **O evento `release: published` chega depois da publicação.** Serve para registrar, não para impedir. Teste a tag,
  ou o que vai ser publicado, antes de criar a release.
- **Publique o que foi testado.** Se o deploy usa imagem, teste e implante o mesmo digest.

Receitas completas, com Docker, forks e monorepo, em [github-actions.md](references/github-actions.md).

## 3. Exija o check no merge

Em **Settings → Rules → Rulesets**, regra *Require status checks to pass*, check `transicao / transicao`. Precisa de
permissão de administração; se a pessoa não tiver, diga a quem pedir.

## 4. Só se a equipe precisar: o servidor

Ele guarda o histórico, responde se uma versão foi aprovada e publica o check como GitHub App. Nada disso é
necessário para bloquear uma publicação. Quando fizer falta, leia [server.md](references/server.md).

## Segurança

- **Nunca use `pull_request_target`** para rodar o teste: ele executaria código de um fork com os segredos do
  repositório.
- Dê a cada job só a permissão de que precisa. Credenciais de deploy ficam no job de deploy.
- O teste executa a aplicação: use dados, bancos e chaves de teste.
- Não rode código de forks em um runner próprio que alcance a rede interna.

## Antes de dizer que está pronto

Confirme cada ponto, e diga qual não pôde ser confirmado:

1. O workflow rodou no GitHub e o relatório está anexado.
2. O job que publica tem `needs` para o teste. Mostre a linha.
3. Uma versão quebrada realmente impede a publicação: verifique em uma branch, com uma mudança que quebre a jornada.
4. A versão A do relatório é a que está no ar, e não a `main`.
