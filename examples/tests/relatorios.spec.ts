import { test, expect } from '@releaselab/playwright';

test('rota carregada sob demanda abre depois do deploy', async ({ page, release }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Início' })).toBeVisible();

  await release.switchTo('B');

  // O código desta rota só é baixado agora, e a aba ainda conhece o nome de arquivo da versão A.
  await page.getByRole('link', { name: 'Relatórios' }).click();
  await expect(page.getByRole('heading', { name: 'Relatórios' })).toBeVisible();
});
