import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { createReadStream, createWriteStream } from 'node:fs';
import { mkdir, readFile, rename, rm, stat, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { Readable } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import { fetchIndex, findBuild, PLATFORMS, stableBuilds } from './pin-index.mjs';
import { checkHooks } from './source-hooks.mjs';

const NOTICES = { license: 'LICENSE.txt', credits: 'CREDITS.html' };

async function hashFile(file) {
  const sha1 = createHash('sha1');
  const sha256 = createHash('sha256');
  for await (const chunk of createReadStream(file)) {
    sha1.update(chunk);
    sha256.update(chunk);
  }
  return { sha1: sha1.digest('hex'), sha256: sha256.digest('hex') };
}

async function sizeOrNull(file) {
  try {
    return (await stat(file)).size;
  } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw error;
  }
}

async function download(url, file, expectedSize) {
  if ((await sizeOrNull(file)) === expectedSize) return;
  const response = await fetch(url);
  if (!response.ok) throw new Error(`${url}: HTTP ${response.status}`);
  const partial = `${file}.part`;
  await pipeline(Readable.fromWeb(response.body), createWriteStream(partial));
  await rename(partial, file);
}

// Windows ships bsdtar in System32; Git Bash's GNU tar treats "C:" as a remote host.
function tarProgram() {
  return process.platform === 'win32' ? path.join(process.env.SystemRoot ?? 'C:\\Windows', 'System32', 'tar.exe') : 'tar';
}

async function extractNotices(archive, artifact, scratch) {
  const out = {};
  for (const [key, name] of Object.entries(NOTICES)) {
    const run = spawnSync(tarProgram(), ['-xjf', path.basename(archive), '-C', scratch, `${artifact}/${name}`], {
      cwd: path.dirname(archive),
      encoding: 'utf8',
    });
    if (run.status !== 0) throw new Error(`tar could not extract ${name} from ${archive}: ${run.stderr || run.error}`);
    const bytes = await readFile(path.join(scratch, artifact, name));
    out[key] = { path: name, bytes: bytes.length, sha256: createHash('sha256').update(bytes).digest('hex') };
  }
  return out;
}

async function platformEntry(pin, platform, file, dir, scratch) {
  const artifact = file.name.replace(/\.tar\.bz2$/, '');
  const archive = path.join(dir, file.name);
  const url = `https://cef-builds.spotifycdn.com/${encodeURIComponent(file.name)}`;
  console.log(`${platform}: ${file.name}`);
  await download(url, archive, file.size);
  const sums = await hashFile(archive);
  const size = await sizeOrNull(archive);
  if (size !== file.size || sums.sha1 !== file.sha1) {
    throw new Error(`${platform}: download does not match the CEF index (index ${file.size} bytes SHA-1 ${file.sha1}; got ${size} bytes SHA-1 ${sums.sha1}); remove ${archive} and retry`);
  }
  const entry = { artifact, archive: file.name, url, archiveBytes: size };
  if (pin.platforms[platform]?.minimumOS) entry.minimumOS = pin.platforms[platform].minimumOS;
  entry.checksums = { sha1: sums.sha1, sha256: sums.sha256 };
  entry.notices = await extractNotices(archive, artifact, scratch);
  return entry;
}

export async function update(pin, pinFile, wanted, cacheDir) {
  if (!wanted) throw new Error('Usage: pin.mjs update <cef_version> [--cache-dir <dir>]');
  const build = findBuild(stableBuilds(await fetchIndex()), wanted);
  const cefVersion = build.cefVersion.split('+chromium-')[0];
  await checkHooks({ cefVersion, chromiumVersion: build.chromiumVersion });
  const dir = cacheDir ?? path.join(os.tmpdir(), 'gormlin-cef-update');
  const scratch = path.join(dir, `notices-${cefVersion.replace('+', '_')}`);
  await mkdir(scratch, { recursive: true });

  const platforms = {};
  for (const platform of Object.keys(PLATFORMS)) {
    platforms[platform] = await platformEntry(pin, platform, build.files[platform], dir, scratch);
  }
  await rm(scratch, { recursive: true, force: true });

  const next = {
    schema: pin.schema,
    cefVersion,
    chromiumVersion: build.chromiumVersion,
    apiVersion: Number(cefVersion.split('.')[0]) * 100,
    sdkCacheRoots: pin.sdkCacheRoots,
    platforms,
  };
  await writeFile(pinFile, `${JSON.stringify(next, null, 2)}\n`);
  console.log(`pin.json: CEF ${cefVersion} / Chromium ${build.chromiumVersion} / API ${next.apiVersion}`);
  console.log('Next: fetch the SDKs (re-verified against these hashes), build every platform, commit pin.json.');
}
