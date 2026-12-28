# Mudar sem quebrar quem está com a página aberta

## Expandir e contrair

Toda mudança incompatível cabe em duas releases compatíveis:

1. **Expandir:** B aceita e devolve o formato antigo e o novo. Páginas de A e de B funcionam.
2. **Contrair:** quando ninguém mais usa o antigo, uma release seguinte o remove.

O teste de transição cobre as duas: a primeira mostra que A→B funciona; a segunda, que as páginas que ainda
podem estar abertas já não dependem do que saiu.

## Ordem, quando front-end e back-end são publicados separados

- **Acrescentar:** primeiro a API, depois a página que usa o que ela ganhou.
- **Remover:** primeiro a página que deixa de usar, depois, passada a janela, a API.

## Quanto tempo manter a compatibilidade

O bastante para as páginas antigas sumirem, e isso se mede: registre no servidor cada uso do formato antigo,
com a versão, e remova quando a contagem ficar em zero por alguns dias. Sem medida, use como piso o prazo máximo
de uma sessão. Notebooks fechados na sexta voltam na segunda com a página de sexta.

Deixe no código a versão em que o formato antigo deixou de ser usado, para que alguém saiba quando apagar.

## Avisar que há uma versão nova

A página pode perguntar a versão ao servidor ao voltar para o primeiro plano e oferecer a atualização. Ofereça,
não force: recarregue só quando não houver nada por salvar.

## Quando não dá para ser compatível

Às vezes a quebra é o objetivo, como ao fechar uma falha de segurança. Então torne-a visível: recuse com uma
resposta que a página antiga saiba mostrar, guarde o que a pessoa digitou e explique o que fazer. No ReleaseLab,
ajuste o que o cenário espera para essa mensagem, em vez de tolerar a falha na `policy`.
