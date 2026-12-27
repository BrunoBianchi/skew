import { test, expect } from '@releaselab/playwright';

test('a jornada continua depois de um deploy', async ({ page, release }) => {
  // Antes do deploy: abra a aplicação e comece uma tarefa real.
  await page.goto('/');

  await release.switchTo('B');

  // Depois do deploy, na mesma aba: termine a tarefa e confira o resultado.
  // Troque esta verificação pela da sua aplicação.
  await page.getByRole('link').first().click();
  await expect(page.getByRole('heading').first()).toBeVisible();
});
