# A conexão em tempo real não sobrevive à troca

## Sinais

- `WebSocket connection to '…' failed` no console, ou nenhuma mensagem: os números param de mudar.
- Exceção ao tratar uma mensagem depois de reconectar: B envia um tipo ou formato que a página de A não
  conhece.

## Por que acontece

O deploy fecha as conexões. Se a página não reconecta, fica parada mostrando dados velhos; se reconecta, passa
a receber de B mensagens no formato novo, com o código de A.

## Correção

- **No servidor:** encerre avisando (no WebSocket, o código 1012 quer dizer reinício do serviço) e espere as
  conexões saírem antes de matar o processo.
- **Mensagens:** só acrescente campos; mantenha os tipos antigos enquanto houver página de A. Se for preciso
  mudar, negocie a versão na conexão (subprotocolo ou primeira mensagem) e responda a cada página no formato
  que ela pediu.
- **Na página, para os próximos deploys:** reconecte com espera crescente e um pouco aleatória, para que todas
  não voltem no mesmo segundo; peça o que perdeu desde o último evento recebido (no SSE, `Last-Event-ID`); e
  ignore tipos desconhecidos em vez de lançar um erro.

## No ReleaseLab

Uma conexão que já estava aberta continua em A depois da troca. Para testar a reconexão, derrube-a no teste,
como o deploy faria. Desligar a rede com `setOffline` não fecha um WebSocket aberto; interceptá-lo, sim:

```ts
const sockets = [];
await page.routeWebSocket(/\/ws/, (ws) => { ws.connectToServer(); sockets.push(ws); }); // antes do goto
await page.goto('/');
await release.switchTo('B');
for (const ws of sockets) await ws.close({ code: 1012 });
```
