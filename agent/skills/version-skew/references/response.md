# A página antiga não entende a resposta da API nova

## Sinais

- A requisição depois da troca volta com 2xx e, logo em seguida, a página lança uma exceção: `Cannot read
  properties of undefined (reading 'x')`, `items.map is not a function`, `Invalid time value`.
- Ou não há erro nenhum: a tela mostra vazio, `undefined`, `NaN` ou `[object Object]`, e o teste falha porque
  o texto esperado não aparece.
- O corpo que B devolve é diferente do que a mesma requisição recebe em A-A.

## Por que acontece

A página de A lê a resposta do jeito antigo. B renomeou, moveu ou removeu um campo, trocou o tipo, pôs a lista
dentro de um objeto para paginar, passou a devolver `null` onde sempre havia um valor, ou criou um valor novo
em um conjunto que a página tratava como fechado.

## Correção

Só acrescente. Devolva o campo novo e mantenha o antigo, com o mesmo significado, enquanto houver página de A
aberta:

```python
# "quantidade" é o que as páginas abertas até a 2.3 leem. Remover quando não houver mais nenhuma.
return {"quantity": order.quantity, "quantidade": order.quantity}
```

- **Estrutura nova** (lista que virou objeto paginado): uma resposta não consegue ser as duas coisas. Publique
  a nova em outra rota, como `/v2/orders`, e deixe a antiga como estava.
- **Valor novo em um conjunto fechado** (`status: "parcial"`): mantenha no campo antigo o valor conhecido mais
  próximo e ponha o detalhe em um campo novo.
- **Valor que pode faltar:** no campo antigo, continue devolvendo o padrão que a página esperava, não `null`.
- **Quando B precisa saber quem pergunta:** a página envia a versão em um cabeçalho, e quem não envia recebe a
  resposta antiga. Isso só ajuda a partir do deploy em que a página passa a enviar.

## Não resolve

- Tratar o `undefined` no front-end novo: quem quebra é a página antiga.
- Devolver só o formato novo porque "o front já foi atualizado": foi, para quem abrir a página de novo.
