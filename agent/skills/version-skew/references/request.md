# A API nova recusa o pedido da página antiga

## Sinais

- A primeira divergência é uma escrita (`POST`, `PUT`, `PATCH`) atendida por B com HTTP 400, 409, 415 ou 422.
- Em A-A o mesmo corpo é aceito. Em B-B a página envia outro corpo: um campo com outro nome, um campo a mais,
  outro tipo.
- A resposta costuma citar o campo: `campo quantity ausente`, `field required`, `Extra inputs are not
  permitted`, `must be a number`.

## Por que acontece

O JavaScript que monta o pedido já está na memória da página e é o de A. B mudou o contrato: renomeou ou
removeu um campo, passou a exigir outro, trocou o tipo ou a unidade, ou começou a recusar campos que não
conhece.

## Correção

Faça B aceitar os dois formatos na entrada e converter para o novo antes da regra de negócio, em um ponto só:

```js
// "quantidade" é o nome que as páginas abertas até a 2.3 enviam. Remover quando não houver mais nenhuma.
const quantity = body.quantity ?? body.quantidade;
```

- **Campo renomeado:** leia o nome novo e, na falta dele, o antigo.
- **Campo novo obrigatório:** na falta, use o valor que descreve o comportamento de antes. Se nenhum valor
  descreve, aceite a ausência e trate o caso.
- **Validação mais rígida:** aplique-a ao formato novo; o antigo continua com a regra de antes.
- **Tipo ou unidade:** aceite os dois só se der para distinguir um do outro, como texto e número. Se não der
  (`10` em reais ou em centavos), use um campo com outro nome ou outra rota. Adivinhar corrompe dados sem
  aviso.
- **Bibliotecas de esquema:** no Pydantic, `Field(validation_alias=AliasChoices("quantity", "quantidade"))`; no
  Zod, `z.preprocess` para renomear antes de validar.

## Não resolve

- Mudar o front-end novo: a página aberta continua com o código antigo.
- Melhorar a mensagem de erro: a pessoa ainda perde o que preencheu.
