# Um endereço que a página antiga usa mudou ou deixou de existir

## Sinais

- HTTP 404, 405 ou 410 depois da troca, em uma rota de API ou em um link (`document`). Em B-B esse caminho nem
  aparece, porque a página nova chama outro.
- A resposta é uma página HTML onde se esperava JSON: `Unexpected token '<', "<!DOCTYPE "... is not valid
  JSON`. É o servidor devolvendo a página inicial para o que não conhece.

Se o que falta é um `.js` ou `.css` do build, o padrão é outro: [asset.md](asset.md).

## Por que acontece

B renomeou ou moveu a rota, trocou o método, mudou o prefixo (`/api` para `/api/v2`) ou o formato do
identificador (número para slug). A página aberta continua chamando o endereço que conhecia.

## Correção

- **Rota de API:** mantenha o caminho antigo apontando para o mesmo código do novo. É mais simples e mais
  seguro do que redirecionar.
- **Se precisar redirecionar uma escrita,** use 307 ou 308, que preservam o método e o corpo. Com 301 e 302 o
  navegador troca o `POST` por `GET`, e o pedido se perde.
- **Página:** redirecione o endereço antigo para o novo, com a query string. Serve também para favoritos e
  links em e-mails, que duram mais do que qualquer aba.
- **Identificador novo:** aceite os dois formatos na mesma rota e resolva para o mesmo registro.
- **Recurso retirado de propósito:** responda no formato de erro que a página antiga sabe mostrar, dizendo o
  que a pessoa deve fazer.
- **Rota desconhecida em `/api/`:** devolva 404 em JSON, nunca a página inicial. O erro fica visível em vez de
  virar uma exceção de leitura.
