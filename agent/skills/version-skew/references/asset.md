# Os arquivos do build antigo sumiram

## Sinais

- `GET` de um `.js` ou `.css` com hash no nome (`/assets/relatorios-BFOQR6uh.js`, `/_next/static/chunks/…`) com
  HTTP 404 depois da troca. Em A-A o mesmo arquivo existe; em B-B a página pede outro nome.
- No console: `Failed to fetch dynamically imported module`, `ChunkLoadError: Loading chunk 12 failed`,
  `Unable to preload CSS`.
- Ou HTTP 200 com `text/html` para um script: `Expected a JavaScript module script but the server responded
  with a MIME type of "text/html"`. O servidor devolveu o `index.html` para um arquivo que não existe.

## Por que acontece

Cada build gera nomes novos. A página de A só pede o pedaço do código de uma tela quando a pessoa a abre
(import dinâmico, rota carregada sob demanda) e, a essa altura, o deploy já apagou o arquivo antigo.

## Correção

Publique o build novo **sem apagar o anterior**. Os nomes têm hash, então os dois convivem na mesma pasta:

- **Bucket ou CDN:** envie os arquivos novos sem a opção de apagar o que não está no build (`aws s3 sync` sem
  `--delete`), e o `index.html` por último, quando tudo o que ele cita já está lá.
- **Imagem Docker:** copie os assets da imagem anterior antes dos novos, com
  `COPY --from=registro/app:versao-anterior /app/dist/assets ./dist/assets`.
- **Pasta no servidor:** não esvazie a pasta de saída entre builds. No Vite, `--emptyOutDir false`; o build da
  versão anterior precisa estar nela.
- **No `releaselab.yml`,** o build de B tem de reproduzir o que o deploy faz. Se o deploy passa a manter os
  arquivos antigos, o `build` de B também mantém.

Junto com isso:

- **Limpe depois, em outra etapa:** apague o que passou de um prazo maior que a vida de uma aba, como 30 dias, **e**
  não está no build atual. Uma regra de expiração do bucket só por idade é perigosa: sem deploy nesse período, ela
  apaga a versão que está no ar.
- `index.html` com `Cache-Control: no-cache`; arquivos com hash, com cache longo e `immutable`.
- Em `/assets/`, arquivo que não existe responde 404, nunca o `index.html`.

## Rede de proteção para os próximos deploys

A página pode recarregar quando um pedaço falta: no Vite, com o evento `vite:preloadError`; em outros, com um
`catch` no import dinâmico. Isso não salva quem já está com a página de A aberta, porque o código que recarrega
não está nela, e recarregar perde o que foi digitado se nada tiver guardado o rascunho. Use como complemento.
