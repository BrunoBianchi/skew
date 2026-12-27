# O teste em TypeScript ou JavaScript

```ts
import { test, expect } from 'releaselab/playwright';

test('pedido começa antes do deploy e termina depois', async ({ page, release }) => {
  await page.goto('/');
  await page.getByLabel('Quantidade').fill('10');

  await release.switchTo('B'); // o deploy acontece aqui, com a página aberta

  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByRole('status')).toHaveText('Pedido salvo');
  expect(await release.readOnlyProbe('totalDePedidos')).toBe(1);
});
```

`test` e `expect` são os do `@playwright/test`, com a fixture `release` a mais:

| Membro | O que faz |
|---|---|
| `release.switchTo('B')` | troca o servidor; nas transições A-A e B-B só marca o ponto |
| `release.readOnlyProbe(nome)` | executa uma probe do `releaselab.yml` na versão ativa |
| `release.active` | `false` fora do ReleaseLab |

O comando `releaselab run` instala o pacote. Para o editor conhecer os tipos antes disso, rode `releaselab sdk`.

## Aproveitar um teste existente

Troque o `import` e ponha o `switchTo` no lugar certo. Em `npx playwright test`, `switchTo` não faz nada, então o
teste continua servindo à suíte normal. Uma probe só existe no ReleaseLab: proteja-a com `if (release.active)`.

Com fixtures próprias:

```ts
import { mergeTests } from '@playwright/test';
import { test as release } from 'releaselab/playwright';
import { test as minha } from './fixtures';

export const test = mergeTests(minha, release);
```

## Cuidados

- Abra a aplicação com caminhos relativos: `page.goto('/')`. O endereço vem do ReleaseLab.
- Não recarregue depois da troca, a não ser que a recarga seja o que está em teste.
- Espere por estado (`toHaveText`, `toBeVisible`), nunca por tempo.
- `storageState` com uma sessão pronta foi emitido por outra execução e esconde problemas de sessão: entre na
  aplicação dentro do teste, antes da troca.
- Para detectar exceções que não mudam a tela, junte-as com `page.on('pageerror', …)` e confira no fim.
- Um cenário executa um teste. Se o arquivo tem vários que usam `release`, escolha com `grep`.
