'use strict';

// As mesmas consultas, pelo cliente de Node. No fim, apaga a release que recebe, o que só um token admin pode fazer.
const assert = require('node:assert/strict');
const { Client } = require('../../sdk/node');

(async () => {
  const [candidate, id, admin] = process.argv.slice(2);
  const lab = new Client();

  const overview = await lab.overview({ days: 7 });
  assert.deepEqual([overview.releases, overview.projects, overview.regressionsOpen.length], [3, 2, 2]);
  const projects = await lab.projects();
  assert.deepEqual(projects.map((p) => [p.name, p.runnable]).sort(), [['estoque-web', true], ['loja', false]]);

  const gate = await lab.gate('loja', candidate);
  assert.deepEqual([gate.approved, gate.verdict], [false, 'TRANSITION_REGRESSION']);
  await assert.rejects(lab.gate('loja', 'nunca-testada'), { status: 404 });

  const release = await lab.release(id);
  assert.equal(release.report.scenarios[0].divergence.event.status, 400);
  const run = (await lab.runs({ project: 'estoque-web' })).find((r) => r.releaseId === id);
  assert.equal((await lab.wait(run.id)).status, 'done');
  assert.match(await lab.runLog(run.id), /TRANSITION_REGRESSION/);
  assert.equal((await lab.cancelRun(run.id)).status, 'done', 'cancelar não muda o que já terminou');

  await assert.rejects(lab.deleteRelease(id), { status: 403 });
  await new Client({ token: admin }).deleteRelease(id);
  await assert.rejects(lab.release(id), { status: 404 });
})().catch((error) => {
  console.error(error);
  process.exit(1);
});
