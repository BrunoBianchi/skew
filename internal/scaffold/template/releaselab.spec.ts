import { test, expect } from 'releaselab/playwright';

test('quem está com a página aberta continua depois do deploy', async ({ page, release }) => {
  const erros: Error[] = [];
  page.on('pageerror', (erro) => erros.push(erro));

  // Antes do deploy: a pessoa abre a aplicação e começa algo.
  await page.goto('/');

  await release.switchTo('B');

  // Depois do deploy, na mesma aba e sem recarregar: ela continua de onde estava.
  // Seguir o primeiro link é só um exemplo. Troque pela sua jornada: preencher, salvar e conferir o resultado.
  const link = page.locator('a[href^="/"]:visible').first();
  if (await link.count()) await link.click();

  await expect(page.locator('body')).not.toBeEmpty();
  expect(erros).toEqual([]);
});
