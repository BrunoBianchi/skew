'use strict';

const assert = require('node:assert/strict');
const http = require('node:http');
const { afterEach, beforeEach, test } = require('node:test');
const { Client, ReleaseLabError } = require('..');

let server;
let client;
let requests;
let answers;

beforeEach(async () => {
  requests = [];
  answers = {};
  server = http.createServer(async (req, res) => {
    let body = '';
    for await (const chunk of req) body += chunk;
    requests.push({ request: `${req.method} ${req.url}`, token: req.headers.authorization, body });
    const list = answers[req.url.split('?')[0]] || [[404, { error: 'não encontrado' }]];
    const [status, content] = list.length > 1 ? list.shift() : list[0];
    res.writeHead(status, status === 302 ? { location: '/outro' } : {});
    res.end(typeof content === 'string' ? content : JSON.stringify(content));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  client = new Client({ url: `http://127.0.0.1:${server.address().port}/`, token: 'segredo' });
});

afterEach(() => {
  server.closeAllConnections();
  server.close();
});

test('o token só trafega com proteção', () => {
  const { RELEASELAB_SERVER_URL: url, RELEASELAB_SERVER_TOKEN: token } = process.env;
  delete process.env.RELEASELAB_SERVER_URL;
  delete process.env.RELEASELAB_SERVER_TOKEN;
  for (const options of [undefined, { url: 'lab.exemplo', token: 't' }, { url: 'https://lab.exemplo' }, { url: 'http://lab.exemplo', token: 't' }]) {
    assert.throws(() => new Client(options), ReleaseLabError);
  }
  new Client({ url: 'http://lab.exemplo', token: 't', allowHttp: true });
  Object.assign(process.env, { RELEASELAB_SERVER_URL: 'https://lab.exemplo', RELEASELAB_SERVER_TOKEN: 't' });
  new Client();
  for (const [name, value] of Object.entries({ RELEASELAB_SERVER_URL: url, RELEASELAB_SERVER_TOKEN: token })) {
    if (value === undefined) delete process.env[name];
    else process.env[name] = value;
  }
});

test('pedidos', async () => {
  answers = {
    '/v1/releases': [[200, []]],
    '/v1/runs': [[202, { id: '1' }]],
    '/v1/releases/a%2Fb': [[204, '']],
    '/v1/releases/1/evidence/x/a%20b.log': [[200, 'log']],
  };
  assert.deepEqual(await client.releases({ project: 'loja & cia', pull: 7, branch: undefined }), []);
  assert.deepEqual(await client.startRun('loja', { b: 'main' }), { id: '1' });
  await client.deleteRelease('a/b');
  assert.equal(String(await client.evidence('1', 'evidence/x/a b.log')), 'log');
  assert.deepEqual(
    requests.map((r) => r.request),
    [
      'GET /v1/releases?project=loja+%26+cia&pull=7',
      'POST /v1/runs',
      'DELETE /v1/releases/a%2Fb',
      'GET /v1/releases/1/evidence/x/a%20b.log',
    ],
  );
  assert.ok(requests.every((r) => r.token === 'Bearer segredo'));
  assert.deepEqual(JSON.parse(requests[1].body), { project: 'loja', b: 'main' });
});

test('gate', async () => {
  answers['/v1/projects/loja/gates/sha256%3Aabc'] = [
    [200, { approved: true }],
    [409, { approved: false, reason: 'reprovada' }],
  ];
  assert.equal((await client.gate('loja', 'sha256:abc')).approved, true);
  assert.equal((await client.gate('loja', 'sha256:abc', { baseline: 'v1' })).reason, 'reprovada');
  await assert.rejects(client.gate('loja', 'nunca testada'), { name: 'ReleaseLabError', status: 404, message: /não encontrado/ });
});

test('um redirecionamento não é seguido', async () => {
  answers = { '/v1/overview': [[302, '']], '/outro': [[200, {}]] };
  await assert.rejects(client.overview(), ReleaseLabError);
  assert.equal(requests.length, 1);
});

test('wait', async () => {
  answers['/v1/runs/1'] = [[200, { status: 'queued' }], [200, { status: 'running' }], [200, { status: 'done' }]];
  assert.equal((await client.wait('1', { interval: 5 })).status, 'done');
  answers['/v1/runs/1'] = [[200, { status: 'running' }]];
  await assert.rejects(client.wait('1', { timeout: 10, interval: 5 }), /não terminou/);
});

test('servidor fora do ar', async () => {
  await assert.rejects(new Client({ url: 'http://127.0.0.1:9', token: 't' }).overview(), /não foi possível falar/);
});
