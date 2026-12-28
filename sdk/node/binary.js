'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { ReleaseLabError } = require('./errors');

const architectures = { x64: 'amd64', arm64: 'arm64' };

/** Procura o programa em RELEASELAB_BIN, no próprio pacote e no PATH, nesta ordem. */
exports.find = () => {
  if (process.env.RELEASELAB_BIN) return process.env.RELEASELAB_BIN;
  const name = `releaselab_${process.platform}_${architectures[process.arch] || process.arch}`;
  const bundled = path.join(__dirname, 'native', name);
  if (fs.existsSync(bundled)) {
    if (!executable(bundled)) fs.chmodSync(bundled, 0o755);
    return bundled;
  }
  for (const folder of (process.env.PATH || '').split(path.delimiter)) {
    const candidate = path.join(folder, 'releaselab');
    if (executable(candidate) && fs.statSync(candidate).isFile() && !isScript(candidate)) return candidate;
  }
  throw new ReleaseLabError(
    `não há um programa releaselab para ${process.platform}/${process.arch}. Instale o pacote de uma release, em ` +
      'https://github.com/BrunoBianchi/skew/releases, ou aponte RELEASELAB_BIN para o programa.',
  );
};

function executable(file) {
  try {
    fs.accessSync(file, fs.constants.X_OK);
    return true;
  } catch {
    return false;
  }
}

// Os comandos que o npm e o pip instalam são scripts que voltariam para cá.
function isScript(file) {
  const fd = fs.openSync(file, 'r');
  try {
    const start = Buffer.alloc(2);
    fs.readSync(fd, start, 0, 2, 0);
    return start.toString() === '#!';
  } finally {
    fs.closeSync(fd);
  }
}
