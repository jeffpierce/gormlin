#!/usr/bin/env node
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { spawnSync } = require('node:child_process');
const windows = require('./windows-runtime');

function root() {
  if (process.platform === 'win32') return windows.root();
  return process.platform === 'darwin'
    ? path.join(os.homedir(), 'Library', 'Caches', 'GormlinRuntime')
    : path.join(os.homedir(), '.cache', 'gormlin-runtime');
}
try {
  if (process.argv[2] === '--runtime-help') {
    console.log('Windows: --rollback-runtime swaps current/previous; --rollback-runtime=VERSION retries that exact target. Reinstall repairs the same version without losing its predecessor. See the package README for interruption behavior.');
    process.exit(0);
  }
  const base = root();
  const currentPath = path.join(base, 'current.json');
  const rollback = process.argv[2] === '--rollback-runtime' || process.argv[2]?.startsWith('--rollback-runtime=');
  if (rollback) {
    if (process.argv.length !== 3) throw new Error('Runtime rollback accepts only its optional =VERSION target');
    const version = process.argv[2].includes('=') ? process.argv[2].slice('--rollback-runtime='.length) : null;
    if (version === '') throw new Error('An exact rollback version cannot be empty');
    if (process.platform === 'win32') {
      process.exit(windows.stage(base, ['-Rollback', ...(version ? ['-Version', version] : [])]));
    }
    if (version) throw new Error('Exact-target rollback is supported by the Windows runtime installer only');
    const previousPath = path.join(base, 'previous.json');
    if (!fs.existsSync(previousPath)) { console.error('No previous Gormlin runtime is available.'); process.exit(1); }
    const previous = JSON.parse(fs.readFileSync(previousPath, 'utf8'));
    const current = JSON.parse(fs.readFileSync(currentPath, 'utf8'));
    fs.writeFileSync(previousPath, `${JSON.stringify(current, null, 2)}\n`);
    fs.writeFileSync(`${currentPath}.tmp`, `${JSON.stringify(previous, null, 2)}\n`);
    fs.renameSync(`${currentPath}.tmp`, currentPath);
    process.exit(0);
  }
  if (!fs.existsSync(currentPath)) { console.error('Gormlin runtime is not installed. Reinstall the npm package.'); process.exit(1); }
  const current = process.platform === 'win32' ? null : JSON.parse(fs.readFileSync(currentPath, 'utf8'));
  const name = process.platform === 'win32' ? 'gormlin.exe' : (current.executable || 'gormlin');
  const executable = process.platform === 'win32' ? windows.executable(base) : path.join(base, 'versions', current.version, name);
  const result = spawnSync(executable, process.argv.slice(2), { stdio: 'inherit' });
  if (result.error) { console.error(result.error.message); process.exit(1); }
  process.exit(windows.status(result));
} catch (error) { console.error(error.message); process.exitCode = 1; }
