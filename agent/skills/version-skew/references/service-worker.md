# O service worker entrega a versão errada

## Sinais

- Depois da troca, uma recarga mostra a página antiga: ela saiu do cache, e a linha do tempo não tem o
  `document` correspondente.
- Um arquivo do build antigo falha no meio da jornada, logo depois que um service worker novo assume.
- O problema some em uma janela anônima.

## Por que acontece

O service worker sobrevive ao deploy e decide o que a página recebe. Dois desencontros são comuns: o antigo
continua entregando a página de A, que conversa com a API de B; ou o novo assume na hora (`skipWaiting()` com
`clients.claim()`) e apaga o cache de onde a página de A ainda ia buscar arquivos.

## Correção

- Não chame `skipWaiting()` sozinho. Deixe o novo esperar as abas antigas fecharem ou pergunte: "Há uma versão
  nova. Atualizar agora?", e só então ative e recarregue.
- Ao ativar, apague apenas os caches que nenhuma página aberta usa. Mantenha o da versão anterior.
- Não guarde respostas de API sem prazo nem versão.
- Enquanto a página antiga puder sair do cache, a API precisa aceitá-la: valem os padrões de
  [request.md](request.md) e [response.md](response.md), com uma janela bem maior.

Para testar, a jornada precisa recarregar ou navegar depois da troca. Sem HTTPS, o navegador só registra
service workers em `localhost`.
