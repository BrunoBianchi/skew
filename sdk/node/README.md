# releaselab para Node.js

Testa se quem está usando a aplicação sobrevive ao próximo deploy: abre a versão A em um navegador real, troca o
servidor para a versão B no meio da jornada e confere se ela termina.

```sh
npm install -D https://github.com/BrunoBianchi/skew/releases/download/v1.0.0/releaselab-1.0.0.tgz
npm install -D @playwright/test && npx playwright install chromium
npx releaselab init
npx releaselab run
```

O pacote traz o comando pronto para Linux e macOS, a fixture do Playwright e o cliente do servidor. Não tem
dependências.

## O teste

```ts
import { test, expect } from 'releaselab/playwright';

test('compra', async ({ page, release }) => {
  await page.goto('/');
  await page.getByRole('button', { name: 'Adicionar' }).click();
  await release.switchTo('B'); // o deploy acontece aqui, com a página aberta
  await page.getByRole('button', { name: 'Finalizar' }).click();
  await expect(page.getByText('Pedido confirmado')).toBeVisible();
});
```

Na suíte normal, com `npx playwright test`, `switchTo` não faz nada e o teste continua valendo.

## A partir de um script

```js
const { run } = require('releaselab');

const report = await run({ config: 'releaselab.yml', a: 'deployed:production', b: 'main' });
if (!report.approved) process.exit(1);
```

`run` devolve o relatório mesmo quando a versão é reprovada. `ReleaseLabError` quer dizer que não foi possível testar.

## Com o servidor

```js
const { Client } = require('releaselab');

const lab = new Client(); // RELEASELAB_SERVER_URL e RELEASELAB_SERVER_TOKEN
const gate = await lab.gate('loja', 'sha256:…');
console.log(gate.approved, gate.reason);
```

A documentação completa está em <https://github.com/BrunoBianchi/skew>.
