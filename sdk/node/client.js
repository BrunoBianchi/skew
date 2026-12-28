'use strict';

const { ReleaseLabError } = require('./errors');

const local = new Set(['localhost', '127.0.0.1', '[::1]']);
const id = encodeURIComponent;

exports.Client = class Client {
  #base;
  #token;
  #timeout;

  constructor(options = {}) {
    const address = options.url || process.env.RELEASELAB_SERVER_URL || '';
    this.#token = options.token || process.env.RELEASELAB_SERVER_TOKEN;
    this.#timeout = options.timeout ?? 30_000;
    let url;
    try {
      url = new URL(address);
    } catch {
      // Tratado abaixo, junto com os esquemas que não servem.
    }
    if (!url || !/^https?:$/.test(url.protocol)) {
      throw new ReleaseLabError('informe o endereço do servidor em url ou em RELEASELAB_SERVER_URL');
    }
    if (!this.#token) throw new ReleaseLabError('informe o token em token ou em RELEASELAB_SERVER_TOKEN');
    if (url.protocol === 'http:' && !local.has(url.hostname) && !options.allowHttp) {
      throw new ReleaseLabError('o servidor precisa usar https://: o token seria enviado sem proteção');
    }
    this.#base = address.replace(/\/+$/, '');
  }

  overview(filter) {
    return this.#json('GET', '/v1/overview', filter);
  }

  projects(filter) {
    return this.#json('GET', '/v1/projects', filter);
  }

  releases(filter) {
    return this.#json('GET', '/v1/releases', filter);
  }

  release(releaseId) {
    return this.#json('GET', `/v1/releases/${id(releaseId)}`);
  }

  async deleteRelease(releaseId) {
    await this.#send('DELETE', `/v1/releases/${id(releaseId)}`);
  }

  async evidence(releaseId, path) {
    const res = await this.#send('GET', `/v1/releases/${id(releaseId)}/${path.split('/').map(id).join('/')}`);
    return Buffer.from(await res.arrayBuffer());
  }

  startRun(project, options) {
    return this.#json('POST', '/v1/runs', undefined, { ...options, project });
  }

  runs(filter) {
    return this.#json('GET', '/v1/runs', filter);
  }

  runStatus(runId) {
    return this.#json('GET', `/v1/runs/${id(runId)}`);
  }

  async runLog(runId) {
    return (await this.#send('GET', `/v1/runs/${id(runId)}/log`)).text();
  }

  cancelRun(runId) {
    return this.#json('POST', `/v1/runs/${id(runId)}/cancel`);
  }

  async wait(runId, { timeout = 1_800_000, interval = 2_000 } = {}) {
    const deadline = Date.now() + timeout;
    for (;;) {
      const run = await this.runStatus(runId);
      if (run.status !== 'queued' && run.status !== 'running') return run;
      if (Date.now() >= deadline) {
        throw new ReleaseLabError(`a execução ${runId} não terminou em ${timeout / 1000} segundos`);
      }
      await new Promise((resolve) => setTimeout(resolve, interval));
    }
  }

  async gate(project, candidate, filter) {
    // O servidor só responde 200 a uma candidata aprovada; a reprovada volta como conflito, com o motivo.
    const res = await this.#send('GET', `/v1/projects/${id(project)}/gates/${id(candidate)}`, filter, undefined, 409);
    return res.json();
  }

  async #json(method, path, query, body) {
    return (await this.#send(method, path, query, body)).json();
  }

  async #send(method, path, query = {}, body, accept) {
    const search = new URLSearchParams(Object.entries(query).filter(([, value]) => value !== undefined)).toString();
    let res;
    try {
      res = await fetch(this.#base + path + (search && `?${search}`), {
        method,
        body: body && JSON.stringify(body),
        headers: { authorization: `Bearer ${this.#token}`, 'content-type': 'application/json', 'user-agent': 'releaselab-node' },
        redirect: 'manual', // seguir levaria o token a outro endereço
        signal: AbortSignal.timeout(this.#timeout),
      });
    } catch (error) {
      throw new ReleaseLabError(`não foi possível falar com o servidor: ${error.cause?.message || error.message}`);
    }
    if (res.ok || res.status === accept) return res;
    const text = await res.text();
    let message = res.statusText;
    try {
      message = JSON.parse(text).error || message;
    } catch {
      // A resposta veio de outra coisa no caminho, como um proxy.
    }
    throw new ReleaseLabError(`o servidor respondeu HTTP ${res.status}: ${message}`, res.status);
  }
};
