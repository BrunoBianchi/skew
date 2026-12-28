# O servidor

`releaselab-api` guarda os resultados em PostgreSQL, com as evidências em disco, e responde a perguntas sobre eles.
O teste não depende dele: com o servidor fora do ar, `releaselab run` decide do mesmo jeito.

## Enviar resultados

Com `RELEASELAB_SERVER_URL` e `RELEASELAB_SERVER_TOKEN` (papel `write`) no ambiente, `releaselab run` envia o
relatório ao terminar. No workflow, são `server-url` e o segredo `server-token`. O que não chegou fica guardado e vai
na próxima vez, ou com `releaselab sync`.

Screenshots, trace e registros só são enviados com `privacy.send_evidence: true`, porque podem mostrar dados.

## Perguntar antes de publicar

Quando quem publica é outro sistema, que não enxerga o job do teste:

```sh
releaselab gate --project loja --candidate sha256:…
```

A saída é 0 só se aquela versão foi testada por completo e aprovada; 1 se foi reprovada; 2 se não há resultado, se foi
inconclusivo ou se o servidor não respondeu. Servidor fora do ar não é aprovação. Prefira o digest da imagem: uma
branch ou tag pode apontar para outra coisa quando o deploy começar.

## A GitHub App

Publica o check `ReleaseLab` no commit e permite repetir um teste pelo botão do próprio GitHub. Pede apenas metadados
e `checks: write`; não lê o código nem implanta nada.

```sh
releaselab-api github app --public-url https://releaselab.empresa.com   # imprime o endereço que cria a App
releaselab-api github link --org empresa --project loja --repo empresa/loja
```

Quem instala a App é um administrador do repositório. Ao reinstalar, execute `github link` de novo.

## Executar no próprio servidor

Só para projetos que quem administra o servidor declarou com `--project org=/caminho/releaselab.yml`. Declarar um
projeto é confiar em todos que podem enviar código àquele repositório, porque o código é executado ali. Um pull request
de fork não entra na fila; não peça o commit dele pelo SHA.
