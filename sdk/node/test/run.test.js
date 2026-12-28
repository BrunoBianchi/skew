'use strict';

const assert = require('node:assert/strict');
const { spawn, spawnSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { afterEach, beforeEach, test } = require('node:test');
const { run, ReleaseLabError } = require('..');
const { find } = require('../binary');

let dir;
const original = { ...process.env };

/** Troca o releaselab por um script. */
function program(body) {
  const file = path.join(dir, 'programa');
  fs.writeFileSync(file, `#!/bin/sh\n${body}\n`, { mode: 0o755 });
  process.env.RELEASELAB_BIN = file;
}

const exists = async (name) => {
  for (let i = 0; i < 500 && !fs.existsSync(path.join(dir, name)); i++) await new Promise((r) => setTimeout(r, 10));
  assert.ok(fs.existsSync(path.join(dir, name)), name);
};

beforeEach(() => {
  dir = fs.mkdtempSync(path.join(os.tmpdir(), 'releaselab-'));
});

afterEach(() => {
  process.env = { ...original };
  fs.rmSync(dir, { recursive: true });
});

test('o relatório volta mesmo quando reprova', async () => {
  program(`echo "$@" > ${dir}/args; echo '{"approved": false}'; exit 1`);
  assert.deepEqual(await run({ config: 'x.yml', a: 'v1', imageB: undefined, repeat: 2 }), { approved: false });
  assert.equal(fs.readFileSync(`${dir}/args`, 'utf8').trim(), 'run --json -c x.yml --a v1 --repeat 2');
  await assert.rejects(run({ perfil: 'quick' }), /opção desconhecida: perfil/);
});

test('não conseguir testar rejeita', async () => {
  program(`echo versão A >&2; echo 'erro: a versão A não existe' >&2; exit 2`);
  await assert.rejects(run(), (e) => e instanceof ReleaseLabError && e.message === 'a versão A não existe');
  program('exit 3');
  await assert.rejects(run(), /código 3/);
  process.env.RELEASELAB_BIN = path.join(dir, 'nada');
  await assert.rejects(run(), /ENOENT/);
});

test('interromper derruba o programa', async () => {
  program(`trap 'touch ${dir}/limpo; exit 1' TERM; touch ${dir}/subiu; while :; do sleep 0.05; done`);
  const abort = new AbortController();
  const result = assert.rejects(run({ signal: abort.signal }), { name: 'AbortError' });
  await exists('subiu');
  abort.abort();
  await result;
  await exists('limpo');
});

test('o comando repassa argumentos, código de saída e sinais', async () => {
  const command = path.join(__dirname, '../bin/releaselab.js');
  program('echo "$1:$2"; exit 1');
  const done = spawnSync(process.execPath, [command, 'gate', 'a b'], { encoding: 'utf8' });
  assert.deepEqual([done.status, done.stdout], [1, 'gate:a b\n']);

  program(`trap 'touch ${dir}/limpo; exit 1' TERM; touch ${dir}/subiu; while :; do sleep 0.05; done`);
  const child = spawn(process.execPath, [command, 'run']);
  await exists('subiu');
  child.kill('SIGTERM');
  assert.equal(await new Promise((resolve) => child.on('exit', resolve)), 1);
  await exists('limpo');
});

test('o comando nunca encontra a si mesmo', () => {
  delete process.env.RELEASELAB_BIN;
  for (const [name, content] of Object.entries({ script: '#!/usr/bin/env node\n', programa: '\x7fELF' })) {
    fs.mkdirSync(path.join(dir, name));
    fs.writeFileSync(path.join(dir, name, 'releaselab'), content, { mode: 0o755 });
  }
  process.env.PATH = `${dir}/script${path.delimiter}${dir}/programa`;
  assert.equal(find(), `${dir}/programa/releaselab`);
  process.env.PATH = `${dir}/script`;
  assert.throws(find, /releases/);
});
