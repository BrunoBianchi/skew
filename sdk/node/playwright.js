'use strict';

const { test: base, expect } = require('@playwright/test');

const control = process.env.RELEASELAB_CONTROL_URL;
const token = process.env.RELEASELAB_CONTROL_TOKEN;
const origin = process.env.RELEASELAB_ORIGIN;
const switchTimeout = Number(process.env.RELEASELAB_SWITCH_TIMEOUT_MS || 0);

async function call(path, body) {
  const res = await fetch(control + path, {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'x-releaselab-token': token },
    body: JSON.stringify(body || {}),
  });
  const data = await res.json();
  if (!res.ok) throw new Error(`ReleaseLab: ${data.error}`);
  return data;
}

const inactive = {
  active: false,
  async switchTo() {},
  async readOnlyProbe(name) {
    throw new Error(
      `ReleaseLab: a probe "${name}" só existe em "releaselab run". Proteja a chamada com release.active.`,
    );
  },
};

exports.expect = expect;
exports.test = base.extend({
  baseURL: async ({ baseURL }, use) => {
    await use(origin || baseURL);
  },

  // Um host fictício em `origin`, como app.test, precisa apontar para o proxy local.
  launchOptions: [
    async ({ launchOptions }, use) => {
      const host = origin && new URL(origin).hostname;
      if (!host || host === 'localhost' || host === '127.0.0.1' || host.endsWith('.localhost')) {
        await use(launchOptions);
        return;
      }
      const args = [...(launchOptions.args || []), `--host-resolver-rules=MAP ${host} 127.0.0.1`];
      await use({ ...launchOptions, args });
    },
    { scope: 'worker' },
  ],

  release: async ({ page, context }, use, testInfo) => {
    if (!control) {
      await use(inactive);
      return;
    }
    await call('/begin');

    const pending = [];
    const report = (kind, message) => {
      pending.push(call('/event', { kind, message }).catch(() => {}));
    };
    context.on('console', (msg) => {
      if (msg.type() === 'error') report('console', msg.text());
    });
    context.on('weberror', (e) => report('pageerror', String(e.error())));
    context.on('requestfailed', (req) => {
      const reason = req.failure()?.errorText || '';
      // ERR_ABORTED é o navegador desistindo sozinho, por exemplo ao navegar.
      if (reason.includes('ERR_ABORTED')) return;
      report('requestfailed', `${req.method()} ${new URL(req.url()).pathname}: ${reason}`);
    });

    const screenshot = async (name) => {
      try {
        const path = testInfo.outputPath(`${name}.png`);
        await page.screenshot({ path, timeout: 5000 });
        await testInfo.attach(name, { path, contentType: 'image/png' });
      } catch {
        // A página pode já ter sido fechada pelo teste.
      }
    };

    await use({
      active: true,
      switchTo: (version) =>
        base.step(`release.switchTo('${version}')`, async () => {
          // Subir a versão B não deve consumir o tempo da jornada.
          if (testInfo.timeout > 0) testInfo.setTimeout(testInfo.timeout + switchTimeout);
          await screenshot('releaselab-checkpoint');
          await call('/switch', { to: version });
        }),
      readOnlyProbe: async (name) => (await call('/probe', { name })).value,
    });

    await screenshot('releaselab-final');
    await Promise.all(pending);
  },
});
