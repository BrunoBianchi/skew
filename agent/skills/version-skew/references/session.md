# A sessão aberta em A não vale em B

## Sinais

- HTTP 401 ou 403, ou redirecionamento para o login, na primeira requisição autenticada que B atende. Em A-A e
  em B-B ela passa, porque ali quem emitiu a sessão é quem a confere.
- A resposta fala em sessão inválida ou expirada, token inválido ou assinatura.

## Por que acontece

B não consegue ler o que A emitiu. As causas mais comuns:

- **A chave que assina o cookie ou o token mudou.** Inclui o caso em que ninguém mudou nada: sem uma chave
  configurada, a aplicação sorteia uma a cada início (`secrets.token_hex()`, `crypto.randomBytes`), e todo
  deploy derruba todas as sessões.
- **A sessão vive na memória do processo,** que termina no deploy.
- **O formato mudou:** nome do cookie, prefixo no Redis, serialização, um dado que B passou a exigir.
- **O alcance mudou:** domínio, caminho ou `SameSite` do cookie.

## Correção

- **Chave sorteada no início:** leia a chave de um segredo que não muda entre deploys, e faça a aplicação
  recusar-se a subir em produção sem ela. No `releaselab.yml`, declare a mesma chave de teste em `app.env`, que
  vale para A e B: é o que o ambiente de verdade passa a fazer.
- **Troca planejada da chave:** assine com a nova e, na leitura, aceite também a anterior.
  - Flask (3.1 ou mais nova) e Django (4.1 ou mais novo): `SECRET_KEY_FALLBACKS`.
  - `itsdangerous`: uma lista de chaves, da mais antiga para a mais nova.
  - `express-session` e `cookie-session`: uma lista com a nova em primeiro lugar.
  - JWT: um `kid` no cabeçalho e as duas chaves públicas no conjunto até o último token antigo vencer.
- **Formato ou nome novo:** procure o novo; na falta, leia o antigo, converta e grave o novo na resposta.
- **Dado novo obrigatório na sessão:** trate a ausência como o valor que A supunha.
- **Sessão em memória:** leve para um armazenamento fora do processo, como o banco ou o Redis.

A sessão que A já emitiu com uma chave perdida não tem conserto: a correção vale do próximo deploy em diante.
Diga isso a quem vai publicar.

## Cuidados

- Aceite só a chave anterior, com prazo. Pular a conferência da assinatura abre a aplicação para qualquer um.
- Se a chave mudou porque vazou, derrubar as sessões é o objetivo. Não aceite a antiga; guarde o que a pessoa
  digitou e devolva depois do novo login.
- A compatibilidade pode sair quando passar o prazo máximo de uma sessão, contado do deploy.
