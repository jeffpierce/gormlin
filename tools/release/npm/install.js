'use strict';
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const https = require('node:https');
const crypto = require('node:crypto');
const { spawnSync } = require('node:child_process');

const targets = require('./targets.json');
const names = { 'win32-x64': 'windows-x64', 'darwin-arm64': 'macos-arm64', 'linux-x64': 'linux-x64' };
const key = names[`${process.platform}-${process.arch}`];
const target = key && targets.targets[key];
if (!target || target.status !== 'supported') {
  const why = target?.reason || 'this operating system and architecture are not declared';
  console.error(`Gormlin has no npm runtime for ${process.platform}/${process.arch}: ${why}`);
  process.exit(1);
}

function runtimeRoot() {
  if (process.platform === 'win32') {
    if (!process.env.LOCALAPPDATA) throw new Error('LOCALAPPDATA is required on Windows');
    return path.join(process.env.LOCALAPPDATA, 'GormlinRuntime');
  }
  if (process.platform === 'darwin') return path.join(os.homedir(), 'Library', 'Caches', 'GormlinRuntime');
  return path.join(os.homedir(), '.cache', 'gormlin-runtime');
}

function download(url, dest) {
  return new Promise((resolve, reject) => {
    const request = https.get(url, response => {
      if (response.statusCode !== 200) return reject(new Error(`artifact download returned HTTP ${response.statusCode}`));
      const output = fs.createWriteStream(dest);
      response.pipe(output);
      output.on('finish', () => output.close(resolve));
      output.on('error', reject);
    });
    request.on('error', reject);
  });
}

function sha256(file) {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256');
    const stream = fs.createReadStream(file);
    stream.on('data', chunk => hash.update(chunk));
    stream.on('error', reject);
    stream.on('end', () => resolve(hash.digest('hex')));
  });
}

function atomicJson(file, data) {
  const temp = `${file}.${process.pid}.${crypto.randomBytes(5).toString('hex')}.tmp`;
  fs.writeFileSync(temp, `${JSON.stringify(data, null, 2)}\n`, { flag: 'wx' });
  fs.renameSync(temp, file);
}

async function installUnix(root) {
  if (target.format !== 'tar.gz') throw new Error(`unsupported archive format for ${key}: ${target.format}`);
  const versions = path.join(root, 'versions');
  const stage = path.join(root, `.stage-${process.pid}-${crypto.randomBytes(6).toString('hex')}`);
  fs.mkdirSync(versions, { recursive: true });
  fs.mkdirSync(stage);
  try {
    const archive = path.join(stage, 'artifact.tar.gz');
    await download(target.artifactUrl, archive);
    const actual = await sha256(archive);
    if (actual !== target.sha256.toLowerCase()) throw new Error(`SHA256 mismatch: expected ${target.sha256}, got ${actual}`);
    const listing = spawnSync('tar', ['-tzf', archive], { encoding: 'utf8' });
    if (listing.status !== 0) throw new Error(`tar listing failed: ${listing.stderr || listing.error}`);
    for (const entry of listing.stdout.split(/\r?\n/).filter(Boolean)) {
      if (entry.startsWith('/') || entry.includes('\\') || entry.split('/').includes('..')) throw new Error(`unsafe archive entry: ${entry}`);
    }
    const extract = spawnSync('tar', ['-xzf', archive, '-C', stage], { encoding: 'utf8' });
    if (extract.status !== 0) throw new Error(`tar extraction failed: ${extract.stderr || extract.error}`);
    const source = path.resolve(stage, target.executable);
    if (!source.startsWith(`${path.resolve(stage)}${path.sep}`) || !fs.statSync(source).isFile()) throw new Error('archive executable path is missing or unsafe');
    fs.chmodSync(source, 0o755);
    const version = spawnSync(source, ['--version'], { encoding: 'utf8' });
    if (version.status !== 0 || !version.stdout.includes(target.buildVersion)) throw new Error(`binary version mismatch: ${version.stdout || version.stderr}`);
    const final = path.join(versions, target.version);
    if (!fs.existsSync(final)) fs.renameSync(stage, final);
    else {
      const installed = path.resolve(final, target.executable);
      const existing = spawnSync(installed, ['--version'], { encoding: 'utf8' });
      if (existing.status !== 0 || !existing.stdout.includes(target.buildVersion)) throw new Error(`version directory already contains another runtime: ${target.version}`);
    }
    const currentFile = path.join(root, 'current.json');
    if (fs.existsSync(currentFile)) atomicJson(path.join(root, 'previous.json'), JSON.parse(fs.readFileSync(currentFile, 'utf8')));
    atomicJson(currentFile, { schema: 1, version: target.version, buildVersion: target.buildVersion, executable: target.executable, updatedUtc: new Date().toISOString() });
  } finally {
    if (fs.existsSync(stage)) fs.rmSync(stage, { recursive: true, force: true });
  }
}

function installWindows(root) {
  const helper = path.join(__dirname, '..', 'windows-stage-update.ps1');
  const result = spawnSync('powershell.exe', ['-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', helper,
    '-RuntimeRoot', root, '-Version', target.version, '-BuildVersion', target.buildVersion,
    '-ArtifactUrl', target.artifactUrl, '-Sha256', target.sha256], { stdio: 'inherit' });
  if (result.status !== 0) throw new Error(`Windows runtime stage failed with status ${result.status}`);
}

try {
  const root = runtimeRoot();
  fs.mkdirSync(root, { recursive: true });
  if (process.platform === 'win32') installWindows(root);
  else installUnix(root).catch(error => { console.error(error.message); process.exitCode = 1; });
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
