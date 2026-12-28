# Qual jornada testar, e onde trocar de versão

## Escolha pela perda

Pergunte: se isto falhar no deploy, o que a pessoa perde? Comece pela jornada mais cara e escreva uma. Três
cenários que alguém mantém valem mais que vinte que ninguém olha.

Boas candidatas têm um intervalo em que a pessoa já começou algo e ainda não terminou:

- um formulário longo, um editor, um carrinho
- um fluxo de várias telas, como cadastro, pagamento ou agendamento
- uma tela que fica aberta o dia inteiro, como atendimento, estoque ou monitoramento
- uma parte da aplicação que só é baixada quando alguém a abre

Procure também no que a mudança toca: uma rota, um campo, um cookie ou uma tabela alterados apontam a jornada que
precisa atravessar a troca.

## Troque no pior momento

A troca precisa acontecer **depois** que a página tem algo que depende de A e **antes** da ação que B vai atender.

| O que pode quebrar | Troque |
|---|---|
| Envio de dados | com o formulário preenchido, antes de salvar |
| Tela carregada sob demanda | depois da tela inicial, antes de abrir a outra |
| Sessão | depois de entrar, antes da primeira ação autenticada |
| Dados guardados no navegador | depois de gravá-los; em seguida, recarregue a página |
| Dados criados por A | depois de criar em A; em seguida, abra ou edite em B |
| Repetição | logo antes do envio; confira a contagem com uma probe |

Erro comum: trocar logo após abrir a página, antes de qualquer estado existir. Se depois da troca o teste
recarrega ou navega sem estado, ele testa só a versão B.

## Confira o resultado, não a mensagem

"Pedido salvo" na tela não prova que o pedido existe, nem que existe uma vez só. Declare uma probe e compare com o
número esperado:

```yaml
probes:
  totalDePedidos: { http: /api/orders/total, field: total }
```

Uma probe só lê. Se for um `command` que consulta o banco, use uma credencial somente leitura.

## Um cenário por risco

Um teste que atravessa a aplicação inteira falha no primeiro problema e esconde os outros. Prefira cenários curtos,
cada um com um único `switchTo`, e um nome que diga o que se perde: `pedido-durante-deploy`.

## Quando a quebra é esperada

Às vezes B recusa a página antiga de propósito. O teste então confere que a pessoa é avisada e não perde o que
digitou.
