Este pull request faz o [ReleaseLab](https://github.com/BrunoBianchi/skew) testar cada mudança e cada release contra quem está com a página aberta na hora do deploy.

Ele abre em um navegador real a versão que está no ar, começa uma jornada, troca o servidor pela versão nova sem recarregar a aba e confere se a jornada termina. Roda em cada pull request, na merge queue e em cada tag `v*` ou release.

## O que entra

| Arquivo | Para quê |
|---|---|
[[- range .Created]]
| `[[.Path]]` | [[purpose .Path]] |
[[- end]]
[[- if .Kept]]

Já existiam e não foram alterados: [[range $i, $f := .Kept]][[if $i]], [[end]]`[[$f.Path]]`[[end]].
[[- end]]

## Antes de aprovar
[[if .Guessed]]
- [ ] **Diga como a aplicação sobe.** Não encontrei um comando de início: troque `start` no `releaselab.yml`.
[[- else]]
- [ ] Confira no `releaselab.yml` como a aplicação sobe. O que está lá foi deduzido dos arquivos do projeto.
[[- end]]
- [ ] Troque a jornada de exemplo pela que mais custa caro quando quebra: preencher, trocar de versão, salvar e conferir.
[[- if .WebServer]]
- [ ] Em `[[.WebServer]]`, desligue o `webServer` quando `process.env.RELEASELAB` existir. Aqui quem sobe a aplicação é o ReleaseLab.
[[- end]]

O teste já roda neste pull request, então dá para ajustar por aqui até ele passar.

## Para uma versão quebrada não ir ao ar

O teste só segura a entrega se o job que publica depender dele.
[[- if .Deploys]] Encontrei estes, que não alterei:
[[range .Deploys]]
- `[[.Job]]`, em `[[.File]]`[[if .Environment]] (ambiente `[[.Environment]]`)[[end]]
[[- end]]
[[- end]]

No workflow que publica, acrescente o teste e faça o job esperar por ele:

```yaml
jobs:
  transicao:
    permissions: { contents: read, deployments: read, pull-requests: write }
    uses: BrunoBianchi/skew/.github/workflows/transition.yml@[[.ToolRef]]
    with:
      profile: release
[[- if .Dir]]
      config: [[.Dir]]/releaselab.yml
      tests-directory: [[.Dir]]
[[- end]]

  [[with .Deploys]][[(index . 0).Job]][[else]]publicar[[end]]:
    needs: transicao
    environment: production # registra o deploy; na próxima vez, é com ele que a versão nova é comparada
```

Para exigir o teste também no merge: **Settings → Rules → Rulesets**, regra *Require status checks to pass*, check `transicao / transicao`. Precisa de permissão de administração.
[[- if .Claude]]

## Claude Code

`.claude/settings.json` recomenda o plugin do ReleaseLab a quem abrir o projeto. Cada pessoa instala com `claude plugin install releaselab@releaselab --scope project`.
[[- end]]
[[- if .Diagnose]]

## Explicação das falhas

O workflow liga um agente de IA que lê a falha e comenta a causa provável. Ele não muda o resultado e só roda se o segredo `ANTHROPIC_API_KEY` existir em **Settings → Secrets and variables → Actions**.
[[- end]]

## Para desinstalar

Apague os arquivos acima. Nenhum serviço ficou instalado, e o ReleaseLab não guardou credencial deste repositório.
