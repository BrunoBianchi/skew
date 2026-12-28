---
name: version-skew
description: >-
  Explica e corrige falhas de version skew: a página aberta na versão antiga quebra quando o servidor passa
  para a nova. Use sempre que um deploy ou uma release quebrar quem já estava com a aplicação aberta: HTTP
  400, 401, 404 ou 500 logo depois de publicar, ChunkLoadError, "Failed to fetch dynamically imported
  module", "Failed to find Server Action", sessão perdida, tela em branco, pedido duplicado, ou o veredito
  TRANSITION_REGRESSION do ReleaseLab. Use também antes de mudar um contrato de API, um cookie, a chave de
  sessão, o esquema do banco ou os assets de um front-end, mesmo que ninguém fale em version skew.
---

# Version skew

Depois de um deploy, o navegador de quem estava com a página aberta continua executando o JavaScript da
versão antiga (A), mas quem responde é o servidor da nova (B). As duas versões passam nos próprios testes; o
que quebra é o encontro entre elas.

Isso define onde a correção fica: **a página aberta já tem o código antigo, e nenhuma mudança no front-end
novo chega até ela.** Quem precisa ceder é o lado que ainda pode mudar: o servidor, a infraestrutura ou o
código novo que lê um estado antigo.

## Como investigar

1. **Confirme que é skew.** Os controles decidem: com A-A e B-B passando e só A-B falhando, é skew. Se B-B
   também falha, é uma regressão comum. Se o veredito é `INCONCLUSIVE` ou `FLAKY`, leia
   [not-skew.md](references/not-skew.md) antes de procurar um culpado.
2. **Ache o ponto em que A-B se separa dos controles.** É o primeiro evento anômalo depois da troca. Compare
   a mesma requisição em A-A e em B-B: o que muda no pedido, na resposta ou no status?
3. **Reconheça o padrão** na tabela abaixo e leia a referência dele.
4. **Prove no código, dos dois lados.** Mostre o trecho de A que envia, grava ou pede, e o trecho de B que
   recusa, lê ou não tem mais. Sem os dois trechos, o que existe é uma hipótese; diga que é.
5. **Corrija onde a correção alcança a página aberta** e rode o teste de novo. Só o motor diz que passou.

O primeiro evento é uma pista, não a causa: um 401 no `POST` pode vir de uma chave de sessão que mudou no
boot, bem antes dele.

## Padrões

| O que se vê depois da troca | Referência |
|---|---|
| Escrita recusada com 400 ou 422, citando um campo | [request.md](references/request.md) |
| Resposta 2xx seguida de exceção na página, `undefined` ou `NaN` | [response.md](references/response.md) |
| 404 ou 405 em rota de API ou página; HTML onde se esperava JSON | [route.md](references/route.md) |
| 404 em `.js` ou `.css` com hash no nome; módulo ou chunk que não carrega | [asset.md](references/asset.md) |
| 401, 403 ou ida para o login na primeira ação autenticada | [session.md](references/session.md) |
| 403, 419 ou 422 só no envio de um formulário, com menção a CSRF | [csrf.md](references/csrf.md) |
| Exceção depois de recarregar ou navegar, lendo `localStorage`, IndexedDB ou a URL | [client-state.md](references/client-state.md) |
| A página nova não chega, ou a antiga volta, em aplicação com service worker | [service-worker.md](references/service-worker.md) |
| Navegação interna que falha ou recarrega tudo; `Failed to find Server Action` | [navigation.md](references/navigation.md) |
| Atualização em tempo real que para; WebSocket ou SSE que cai | [realtime.md](references/realtime.md) |
| 500 em B só com registro, fila ou cache criado por A | [data.md](references/data.md) |
| Total maior que o esperado; a mesma escrita duas vezes | [duplicate.md](references/duplicate.md) |

Para planejar uma mudança sem quebrar ninguém, a ordem dos deploys e quando remover a compatibilidade, leia
[rollout.md](references/rollout.md).

## Regras da correção

- **Não mude o teste para ele passar**, nem o `policy.allow`, nem os cenários. O teste está mostrando o que a
  pessoa vai sofrer.
- **Prefira aceitar os dois formatos** a detectar versões. Funciona também para quem voltou de um notebook
  fechado há três dias.
- **Diga até quando a compatibilidade fica**, em um comentário no código, com a versão em que o formato antigo
  deixou de ser usado. Compatibilidade sem prazo vira código que ninguém tem coragem de apagar.
- **Não afrouxe a segurança.** Aceitar a chave anterior é compatibilidade; aceitar qualquer assinatura é uma
  falha.
- **Recarregar a página à força não é correção**: troca um erro por perder o que a pessoa digitou.

## O que entregar

Quem lê quer decidir rápido. Nesta ordem: a causa em uma frase; as provas (evento, trecho de A, trecho de B,
com arquivo e linha); a correção; e quando ela pode sair. Separe o que você viu do que supõe.
