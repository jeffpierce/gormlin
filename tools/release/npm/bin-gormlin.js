#!/usr/bin/env node
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { spawnSync } = require('node:child_process');

function root() {
  if (process.platform === 'win32') return path.join(process.env.LOCALAPPDATA || '', 'GormlinRuntime');
  return process.platform === 'darwin'
    ? path.join(os.homedir(), 'Library', 'Caches', 'GormlinRuntime')
    : path.join(os.homedir(), '.cache', 'gormlin-runtime');
}
const base = root();
const currentPath = path.join(base, 'current.json');
if (process.argv[2] === '--rollback-runtime') {
  const helper = path.join(__dirname, '..', 'windows-stage-update.ps1');
  if (process.platform === 'win32') {
    const result = spawnSync('powershell.exe', ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', helper, '-RuntimeRoot', base, '-Rollback'], { stdio: 'inherit' });
    process.exit(result.status || 0);
  }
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
const current = JSON.parse(fs.readFileSync(currentPath, 'utf8'));
if (current.schema !== 1 || !/^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$/.test(current.version)) {
  console.error('Gormlin runtime pointer is invalid. Reinstall the npm package.'); process.exit(1);
}
const name = process.platform === 'win32' ? 'gormlin.exe' : (current.executable || 'gormlin');
if (path.isAbsolute(name) || name.split(/[\\/]/).includes('..')) { console.error('Gormlin executable path is invalid.'); process.exit(1); }
const executable = path.join(base, 'versions', current.version, name);
const result = spawnSync(executable, process.argv.slice(2), { stdio: 'inherit' });
if (result.error) { console.error(result.error.message); process.exit(1); }
process.exit(result.status === null ? 1 : result.status);
