# O token do formulário aberto é recusado

## Sinais

- HTTP 403 (Django), 419 (Laravel) ou 422 (Rails) em um `POST` de formulário aberto antes da troca, com `CSRF`
  ou "token" na resposta ou no registro do servidor.
- As leituras continuam funcionando, e a sessão continua válida. Se a sessão também caiu, resolva primeiro a
  sessão: [session.md](session.md). O token costuma depender dela.

## Por que acontece

O token foi escrito no HTML por A. B o recusa porque a chave que o assina mudou, porque o nome do campo, do
cabeçalho ou do cookie mudou, ou porque o token está ligado a uma sessão que B não reconhece.

## Correção

- **Chave:** aceite na conferência a chave anterior, com o mesmo mecanismo e o mesmo prazo usados na sessão.
- **Nome:** leia o campo, o cabeçalho ou o cookie novo e, na falta, o antigo.
- **Token ligado à sessão:** mantenha a sessão válida entre as versões e o token volta a valer.

Para os próximos deploys, a página pode buscar um token novo quando receber a recusa e repetir o envio uma vez,
sem apagar o formulário. Só ajuda quem abrir a página depois que esse código for publicado.

## Cuidados

Não desligue a proteção na rota para o teste passar. Se não for possível aceitar o token antigo, guarde o que
foi digitado e devolva o formulário preenchido, com um token novo.
