import { test, expect } from '@releaselab/playwright';

test('pedido começa antes do deploy e termina depois', async ({ page, release }) => {
  await page.goto('/');
  await page.getByLabel('Quantidade').fill('10');

  await release.switchTo('B');

  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByRole('status')).toHaveText('Pedido salvo');

  // A tela dizer "salvo" não basta: o pedido precisa existir uma única vez.
  expect(await release.readOnlyProbe('totalDePedidos')).toBe(1);
});
