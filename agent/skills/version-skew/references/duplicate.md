# A mesma ação acontece duas vezes

## Sinais

- Uma probe mostra 2 onde os controles mostram 1, ou o teste falha em uma contagem.
- Duas escritas iguais na linha do tempo, uma de cada lado da troca, ou a segunda depois de um erro de rede.

## Por que acontece

A resposta se perdeu na troca. A página repetiu o pedido, ou a pessoa clicou de novo, e o servidor não tinha
como saber que o primeiro já tinha valido. Também acontece quando o controle de repetição existe, mas fica na
memória de A.

## Correção

- Crie a chave de idempotência na página, quando a ação começa, e envie a mesma em todas as tentativas, por
  exemplo no cabeçalho `Idempotency-Key`.
- No servidor, grave a chave com restrição de unicidade, na mesma transação do efeito e em um lugar que A e B
  compartilham. Na repetição, devolva a resposta da primeira vez.
- Enquanto houver páginas que não enviam a chave, use uma identidade natural, como cliente, itens e um
  intervalo curto, e na dúvida avise em vez de gravar.
- Não repita sozinho uma escrita que não tenha chave.

## Cuidados

Desabilitar o botão depois do clique evita o clique duplo, não a repetição automática nem a segunda aba.
