'use strict';

const { spawn } = require('node:child_process');
const { find } = require('./binary');
const { ReleaseLabError } = require('./errors');

const flags = {
  config: '-c',
  a: '--a',
  b: '--b',
  imageA: '--image-a',
  imageB: '--image-b',
  profile: '--profile',
  scenario: '--scenario',
  transition: '--transition',
  repeat: '--repeat',
  out: '--out',
};

exports.run = async (options = {}) => {
  const args = ['run', '--json'];
  for (const [name, value] of Object.entries(options)) {
    if (value === undefined || name === 'cwd' || name === 'env' || name === 'signal') continue;
    if (!flags[name]) throw new TypeError(`opção desconhecida: ${name}`);
    args.push(flags[name], String(value));
  }
  options.signal?.throwIfAborted();
  const child = spawn(find(), args, {
    cwd: options.cwd,
    env: { ...process.env, ...options.env },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  // Interromper aqui interrompe o teste, que ainda derruba os servidores que subiu.
  const stop = () => child.kill('SIGTERM');
  options.signal?.addEventListener('abort', stop);
  const output = [];
  let progress = '';
  child.stdout.on('data', (chunk) => output.push(chunk));
  child.stderr.setEncoding('utf8').on('data', (text) => {
    process.stderr.write(text);
    progress = (progress + text).slice(-8192);
  });
  try {
    const code = await new Promise((resolve, reject) => child.on('error', reject).on('close', resolve));
    options.signal?.throwIfAborted();
    if (output.length === 0) {
      const text = progress.trim();
      const start = text.lastIndexOf('erro: ');
      throw new ReleaseLabError(
        (start < 0 ? text : text.slice(start + 'erro: '.length)) || `o releaselab terminou com o código ${code}`,
      );
    }
    return JSON.parse(Buffer.concat(output).toString());
  } finally {
    options.signal?.removeEventListener('abort', stop);
  }
};
