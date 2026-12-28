# O estado guardado no navegador tem o formato antigo

## Sinais

- A falha aparece depois de uma recarga ou navegação posterior à troca (`document` atendido por B): a página
  **nova** lê o que a antiga gravou.
- Exceção em código de B ao ler `localStorage`, `sessionStorage`, IndexedDB ou parâmetros da URL: `Cannot read
  properties of undefined`, `Unexpected end of JSON input`, `"undefined" is not valid JSON`.
- B-B passa porque lá o estado já nasceu no formato novo.

## Por que acontece

O navegador guarda dados que sobrevivem ao deploy, e B mudou o formato sem cuidar do que já estava gravado.
Aqui o sentido se inverte: quem quebra é o código novo, então a correção no front-end de B funciona.

## Correção

Leia com tolerância, converta e grave no formato novo:

```js
function readCart() {
  const saved = JSON.parse(localStorage.getItem('carrinho') ?? 'null');
  if (Array.isArray(saved)) return { version: 2, items: saved }; // até a 2.3 o carrinho era só a lista
  return saved ?? { version: 2, items: [] };
}
```

- Guarde a versão do formato junto do valor. Da próxima vez, a conversão é uma condição, não uma adivinhação.
- Se não for possível converter, descarte só aquela chave e avise. Rascunho apagado em silêncio é perda de
  dados.
- **Abas antigas e novas convivem.** Se a aba de A continua aberta, ela vai ler o que B gravou. Quando os
  formatos são incompatíveis, use outra chave (`carrinho:v2`) e mantenha a antiga por um tempo.
- **IndexedDB:** converta em `onupgradeneeded`, e feche a conexão em `onversionchange`. Sem isso, a aba antiga
  aberta deixa a nova esperando no evento `blocked`.
- **URL:** links salvos usam os parâmetros antigos. Aceite os dois nomes.
