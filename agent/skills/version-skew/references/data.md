# B não lê o que A gravou

## Sinais

- HTTP 500 em B ao ler ou alterar algo criado antes da troca. Em B-B a mesma rota passa, porque o registro foi
  criado por B.
- No registro do servidor: coluna que não existe, violação de `NOT NULL`, valor desconhecido em uma enumeração,
  `KeyError` ou erro ao desserializar.
- Uma probe com valor diferente do que os controles mostram.

## Por que acontece

O banco, a fila e o cache são os mesmos antes e depois do deploy. B espera um formato que só os registros novos
têm: uma coluna preenchida, um nome novo, um objeto serializado de outro jeito.

## Correção

Mude o esquema em etapas, cada uma compatível com a versão que ainda está no ar:

1. **Expandir:** crie a coluna ou tabela nova, aceitando nulo. A nem percebe.
2. **Conviver:** B grava nos dois lugares e lê o novo, com recuo para o antigo.
3. **Preencher:** complete os registros antigos em lotes.
4. **Contrair,** em outra release: leia só o novo, exija o preenchimento e, por fim, apague o antigo.

- Renomear uma coluna em um passo só quebra A enquanto as duas versões estão no ar, e impede o rollback.
- **Fila e cache:** ponha a versão na mensagem ou no prefixo da chave, e faça quem consome aceitar as duas.
- **Leitura:** trate a ausência do dado novo como o caso normal até o preenchimento terminar.

## No ReleaseLab

B só sobe no momento da troca, então uma migração executada no início de B acontece ali. Depois da troca A não
recebe mais requisições: o caso em que réplicas de A continuam atendendo com o banco já migrado não é simulado,
e precisa ser conferido na revisão da migração.
