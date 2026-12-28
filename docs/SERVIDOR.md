# O servidor

`releaselab-api` é o servidor em Go. Ele reúne os resultados de vários projetos em PostgreSQL, responde se uma versão
pode ser publicada, fala com o GitHub e, nos projetos que você autorizar, executa os testes com o mesmo motor do comando.

**Ele é opcional.** `releaselab run` decide sozinho, com ou sem servidor.

- [Subir](#subir)
- [Organizações e tokens](#organizações-e-tokens)
- [Enviar resultados](#enviar-resultados)
- [Perguntar antes de publicar](#perguntar-antes-de-publicar)
- [API](#api)
- [Executar no próprio servidor](#executar-no-próprio-servidor)
- [Dados e retenção](#dados-e-retenção)
- [Variáveis e opções](#variáveis-e-opções)
- [Se algo parar](#se-algo-parar)
- [O que ele não faz](#o-que-ele-não-faz)

## Subir

Com Docker, a partir de um clone deste repositório:

```sh
export POSTGRES_PASSWORD="$(openssl rand -hex 24)"     # guarde: o banco passa a depender dela
docker compose -f deploy/compose.yml up -d
curl http://127.0.0.1:8080/healthz
```

Sem Docker, com um PostgreSQL seu:

```sh
go install github.com/BrunoBianchi/skew/cmd/releaselab-api@latest
export RELEASELAB_DATABASE_URL=postgres://usuario:senha@localhost:5432/releaselab
releaselab-api serve --data /var/lib/releaselab
```

As tabelas são criadas na primeira partida e atualizadas nas seguintes.

A API atende só em `127.0.0.1`. Para receber resultados do CI, ponha na frente um proxy com HTTPS, como Caddy ou nginx, e
informe o endereço em `--public-url`. O comando se recusa a enviar o token por `http://` a outra máquina.

## Organizações e tokens

Um token pertence a uma organização e só enxerga o que é dela. A organização nasce com o primeiro token:

```sh
releaselab-api token create --org empresa --name ci-loja --role write
```

Com o Docker, prefixe com `docker compose -f deploy/compose.yml exec api /usr/local/bin/`. O token aparece uma vez; o banco
guarda só o resumo criptográfico dele.

| Papel | Pode |
|---|---|
| `read` | consultar resultados e o gate |
| `write` | também enviar resultados, pedir e cancelar execuções |
| `admin` | também apagar resultados |

Nenhum papel cria tokens, muda permissões ou declara projetos: isso é feito por quem tem acesso à máquina.
`releaselab-api token list` mostra os tokens, e `token revoke --id` desliga um na hora.

## Enviar resultados

Com as duas variáveis no ambiente, `releaselab run` envia o relatório ao terminar:

```sh
export RELEASELAB_SERVER_URL=https://releaselab.empresa.com
export RELEASELAB_SERVER_TOKEN=rl_…
```

Elas nunca vêm do `releaselab.yml`: um pull request poderia trocar o endereço e receber o token. No GitHub, veja
[Guardar os resultados no servidor](GITHUB.md#guardar-os-resultados-no-servidor).

Uma falha no envio é um aviso, e a saída do comando continua sendo a do teste. O que não chegou fica em uma fila local
de até 20 execuções e vai na próxima vez, ou com `releaselab sync`. Enviar duas vezes não duplica.

Screenshots, trace e registros só vão com `privacy.send_evidence: true` no projeto, porque podem mostrar dados.

## Perguntar antes de publicar

Quando quem publica é outro sistema, que não enxerga o job do teste:

```sh
releaselab gate --project loja --candidate sha256:… && ./deploy.sh
```

| Saída | HTTP | Significa |
|---|---|---|
| 0 | 200 | a versão foi testada por completo e aprovada |
| 1 | 409 | foi reprovada |
| 2 | 409, 404 ou sem resposta | foi inconclusiva, não há teste completo dela ou o servidor não respondeu |

Prefira o digest da imagem ou o SHA do commit: uma branch ou tag pode apontar para outra coisa quando o deploy começar.
Com `--baseline`, o gate também exige que a comparação tenha sido com aquela versão.

Em Python e em Node.js, `Client().gate("loja", "sha256:…")` devolve o mesmo resultado; os exemplos estão no README de
cada pacote.

## API

Toda rota em `/v1` exige `Authorization: Bearer <token>`. As respostas são JSON, e um erro traz `{"error": "…"}`. O que é de
outra organização responde 404, como o que não existe.

| Rota | Papel | O que faz |
|---|---|---|
| `GET /healthz` | nenhum | confere o servidor e o banco |
| `GET /v1/overview?days=30&project=` | `read` | resumo do período e regressões em aberto |
| `GET /v1/projects?days=30` | `read` | projetos, versões em uso e última análise |
| `GET /v1/projects/{project}/gates/{candidate}?baseline=` | `read` | diz se a versão pode ser publicada |
| `POST /v1/projects/{project}/started` | `write` | avisa que um teste começou |
| `GET /v1/releases?project=&verdict=&branch=&pull=&before=&limit=` | `read` | lista as análises, da mais nova para a mais antiga |
| `POST /v1/releases` | `write` | recebe um relatório, até 32 MB |
| `GET /v1/releases/{id}` | `read` | relatório completo |
| `DELETE /v1/releases/{id}` | `admin` | apaga o relatório e as evidências |
| `GET /v1/releases/{id}/report.html` | `read` | relatório para ler no navegador |
| `GET /v1/releases/{id}/evidence/{path...}` | `read` | um arquivo de evidência |
| `PUT /v1/releases/{id}/evidence/{path...}` | `write` | envia um arquivo citado no relatório, até 100 MB |
| `GET /v1/runs?project=&limit=` | `read` | execuções pedidas ao servidor |
| `POST /v1/runs` | `write` | põe uma execução na fila |
| `GET /v1/runs/{id}` | `read` | estado de uma execução |
| `GET /v1/runs/{id}/log` | `read` | registro dela, mascarado quando termina |
| `POST /v1/runs/{id}/cancel` | `write` | cancela |
| `POST /v1/integrations/github/webhook` | assinatura | eventos da GitHub App; só existe com ela configurada |

O relatório e as evidências abrem no navegador, que pede o token como senha; o usuário pode ficar vazio. Os tipos estão
prontos nos pacotes de [Python](../sdk/python) e [Node.js](../sdk/node).

## Executar no próprio servidor

O servidor só executa projetos que você declarou ao subir:

```sh
releaselab-api serve --project empresa=/srv/loja/releaselab.yml
```

```sh
curl -H "Authorization: Bearer $TOKEN" -d '{"project":"loja","a":"deployed","b":"main"}' \
  https://releaselab.empresa.com/v1/runs
```

O pedido escolhe versões, perfil e cenário. Nunca um comando, uma imagem ou um caminho: isso vem do arquivo que está no
servidor. A fila roda uma execução por vez.

**Declarar um projeto é confiar em todos que podem enviar código àquele repositório**, porque o build e a aplicação deles
rodam nesta máquina, com o usuário do servidor. Por isso:

- use uma máquina ou VM só para isso, sem acesso à rede interna nem a credenciais de produção;
- rode com um usuário sem privilégios e fora do grupo `docker`, a não ser que os testes usem imagens;
- não declare projetos de clientes ou de quem você não conhece. Eles devem testar no próprio CI e enviar só o resultado.

Um pull request de fork não entra na fila: os eventos do GitHub não o colocam lá, e a API recusa referências de pull
request. Um commit pode ser pedido pelo SHA por quem tem um token `write`; não peça o de um fork que você não leu.

A imagem Docker do servidor não traz git, navegador nem shell, e por isso não executa testes: para executar, instale o
binário em uma máquina com as ferramentas do projeto.

## Dados e retenção

- Um resultado é apagado 90 dias depois de chegar, com as evidências. Mude com `--retention-days`; `0` guarda para sempre.
- `DELETE /v1/releases/{id}` apaga antes disso.
- Os relatórios ficam no PostgreSQL; evidências e registros, em `--data`. Um backup precisa dos dois.
- Os relatórios chegam mascarados pelo comando. O servidor não tenta mascarar de novo um screenshot.

## Variáveis e opções

| Variável | Para quê |
|---|---|
| `RELEASELAB_DATABASE_URL` | endereço do PostgreSQL; obrigatória |
| `RELEASELAB_GITHUB_APP_ID`, `RELEASELAB_GITHUB_APP_KEY`, `RELEASELAB_GITHUB_WEBHOOK_SECRET` | a [GitHub App](GITHUB.md#a-github-app); as três ou nenhuma |

| Opção de `serve` | Padrão | |
|---|---|---|
| `--listen` | `127.0.0.1:8080` | endereço em que a API atende |
| `--data` | `releaselab-data` | pasta das evidências e dos registros |
| `--public-url` | | endereço público, usado nos links dos checks |
| `--retention-days` | `90` | prazo de guarda |
| `--project org=arquivo` | | projeto que o servidor pode executar; pode repetir |

O servidor tira os segredos do próprio ambiente ao ler, e nenhum processo de teste os recebe.

## Se algo parar

| Parou | O que acontece |
|---|---|
| o servidor | os testes continuam decidindo; os resultados esperam na fila local; o gate responde 2, nunca aprovado |
| o servidor, durante uma execução | cerca de dois minutos depois que ele volta, ela termina como `failed`, sem veredito, e o check fica vermelho; peça de novo |
| o GitHub | os checks são reenviados por cerca de 6 horas, com espera crescente |
| o banco | a API responde erro, e `/healthz`, 503 |

Um webhook repetido é ignorado pelo identificador da entrega, e um evento atrasado não apaga um resultado mais novo.

## O que ele não faz

Ainda não há painel na web, contas de pessoas, login único nem avisos por Slack ou webhook de saída. Para reagir a um
resultado, use o passo seguinte do seu workflow ou consulte a API.
