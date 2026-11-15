'use strict';
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const { spawnSync } = require('node:child_process');

function plain(file) {
  for (let current = path.resolve(file); ; current = path.dirname(current)) {
    try { if (fs.lstatSync(current).isSymbolicLink()) throw new Error('Runtime paths cannot contain links or junctions'); }
    catch (error) { if (error.code !== 'ENOENT') throw error; }
    if (path.dirname(current) === current) break;
  }
}

function root() {
  const local = process.env.LOCALAPPDATA;
  if (!local || !/^(?:[A-Za-z]:[\\/]|\\\\[^\\]+\\[^\\]+\\)/.test(local) || local.startsWith('\\\\?\\')) {
    throw new Error('An absolute drive or UNC LOCALAPPDATA directory is required on Windows');
  }
  const result = path.join(local, 'GormlinRuntime');
  plain(result);
  return result;
}

function status(result) {
  if (result.error) throw result.error;
  if (!Number.isInteger(result.status)) throw new Error(`Runtime child did not return an exit code${result.signal ? ` (${result.signal})` : ''}`);
  return result.status;
}

function stage(base, args) {
  const helper = path.join(__dirname, 'windows-stage-update.ps1');
  if (!fs.statSync(helper).isFile()) throw new Error('Missing Windows runtime stage helper');
  if (!process.env.SystemRoot || !path.isAbsolute(process.env.SystemRoot)) throw new Error('SystemRoot is required to locate Windows PowerShell');
  const powershell = path.join(process.env.SystemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
  return status(spawnSync(powershell, ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', helper,
    '-RuntimeRoot', base, ...args], { stdio: 'inherit' }));
}

function executable(base) {
  const pointer = path.join(base, 'current.json');
  plain(pointer);
  if (!fs.statSync(pointer).isFile() || fs.statSync(pointer).size > 65536) throw new Error('Invalid runtime selection document');
  let current;
  try { current = JSON.parse(fs.readFileSync(pointer, 'utf8')); }
  catch { throw new Error('Runtime selection JSON cannot be read; the pointer was preserved'); }
  if (!current || ![1, 2].includes(current.schema) || typeof current.version !== 'string' ||
      !/^[0-9A-Za-z][0-9A-Za-z.+_-]{0,127}$/.test(current.version) || current.version.endsWith('.') ||
      /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)/i.test(current.version) ||
      typeof current.buildVersion !== 'string' || !current.buildVersion ||
      (current.executable && current.executable !== 'gormlin.exe')) throw new Error('Invalid Windows runtime selection');
  const file = path.join(base, 'versions', current.version, 'gormlin.exe');
  plain(file);
  if (!fs.statSync(file).isFile()) throw new Error('Selected runtime executable is missing');
  if (current.schema === 2) {
    if (current.executable !== 'gormlin.exe') throw new Error('Selected executable name is invalid');
    if (!/^[a-f0-9]{64}$/i.test(current.executableSha256 || '')) throw new Error('Selected executable identity is missing');
    const digest = crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
    if (digest !== current.executableSha256.toLowerCase()) throw new Error('Selected executable identity differs from the installed runtime');
  }
  return file;
}

module.exports = { root, stage, status, executable };
