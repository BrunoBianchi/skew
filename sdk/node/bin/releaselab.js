#!/usr/bin/env node
'use strict';

const { spawn } = require('node:child_process');
const { find } = require('../binary');

let child;
try {
  child = spawn(find(), process.argv.slice(2), { stdio: 'inherit' });
} catch (error) {
  fail(error);
}
child.on('error', fail);
// O programa derruba os servidores que subiu antes de sair; este processo espera por ele.
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => child.kill(signal));
child.on('exit', (code, signal) => process.exit(signal ? 2 : code));

function fail(error) {
  console.error(`erro: ${error.message}`);
  process.exit(2);
}
