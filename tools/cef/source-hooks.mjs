import { spawnSync } from 'node:child_process';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { checkPopupHook } from './popup-hook-check.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const patchDir = path.join(here, 'patches');
const patchNames = ['branding.patch', 'extension-create.patch'];

function command(name, args, cwd, input) {
  const result = spawnSync(name, args, { cwd, input, encoding: 'utf8' });
  if (result.status !== 0) {
    throw new Error(`${name} ${args.join(' ')} in ${cwd}: ${result.stderr?.trim() || result.error || `exit ${result.status}`}`);
  }
  return result.stdout;
}

function cefCommit(pin) {
  const commit = pin.cefVersion.match(/\+g([a-f0-9]{7,40})$/)?.[1];
  if (!commit) throw new Error(`CEF hook check needs a CEF commit in ${pin.cefVersion}`);
  return commit;
}

async function patchSet() {
  return Promise.all(patchNames.map(async name => ({
    name,
    input: (await readFile(path.join(patchDir, name), 'utf8')).replace(/\r\n/g, '\n'),
  })));
}

function patchFiles(input, cwd) {
  return command('git', ['apply', '--numstat', '-z'], cwd, input)
    .split('\0').filter(Boolean).map(entry => {
      const file = entry.split('\t')[2];
      if (!file || !/^[\w./-]+$/.test(file) || file.split('/').some(part => ['.', '..', ''].includes(part))) {
        throw new Error(`Unsupported custom CEF patch path: ${entry}`);
      }
      return file;
    });
}

async function requireSourceVersion(pin, root) {
  const compatibility = await readFile(path.join(root, 'cef', 'CHROMIUM_BUILD_COMPATIBILITY.txt'), 'utf8');
  const wanted = compatibility.match(/^\s*'chromium_checkout':\s*'refs\/tags\/([\d.]+)'/m)?.[1];
  if (wanted !== pin.chromiumVersion) {
    throw new Error(`CEF ${pin.cefVersion} requires Chromium ${wanted ?? '(unspecified)'}, pin has ${pin.chromiumVersion}`);
  }
  const chromeVersion = await readFile(path.join(root, 'chrome', 'VERSION'), 'utf8');
  const actual = [...chromeVersion.matchAll(/^(?:MAJOR|MINOR|BUILD|PATCH)=(\d+)\r?$/gm)]
    .map(match => match[1]).join('.');
  if (actual !== wanted) throw new Error(`Chromium source is ${actual}, expected ${wanted}`);
}

async function checkSymbolExports(cefRoot) {
  const exportMap = await readFile(path.join(cefRoot, 'libcef_dll', 'libcef.lst'), 'utf8');
  const build = await readFile(path.join(cefRoot, 'BUILD.gn'), 'utf8');
  const header = await readFile(path.join(cefRoot, 'include', 'internal', 'cef_export.h'), 'utf8');
  if (!/\bglobal:\s*cef_\*\s*;/.test(exportMap) || !build.includes('//cef/libcef_dll/libcef.lst') ||
      !header.includes('#define CEF_EXPORT __declspec(dllexport)') ||
      !header.includes('#define CEF_EXPORT __attribute__((visibility("default")))')) {
    throw new Error('CEF custom hook export rules changed in libcef.lst, BUILD.gn or cef_export.h');
  }
}

function applyPatches(root, patches, check) {
  const args = ['apply', '--whitespace=nowarn'];
  if (check) args.push('--check');
  // A single apply checks all hook hunks before it writes any file.
  try {
    command('git', args, root, patches.map(({ input }) => input).join('\n'));
  } catch (error) {
    const names = patches.map(({ name }) => name).join(', ');
    throw new Error(`CEF custom hook patch context changed (${names}). Recheck the indicated CEF/Chromium seam.\n${error.message}`);
  }
}

export async function applyHooks(pin, root, check) {
  const commit = command('git', ['rev-parse', 'HEAD'], path.join(root, 'cef')).trim();
  if (!commit.startsWith(cefCommit(pin))) throw new Error(`CEF source is ${commit}, expected ${cefCommit(pin)}`);
  await requireSourceVersion(pin, root);
  await checkPopupHook(path.join(root, 'cef'));
  await checkSymbolExports(path.join(root, 'cef'));
  const patches = await patchSet();
  applyPatches(root, patches, check);
  console.log(`CEF ${pin.cefVersion} source hooks ${check ? 'applicable' : 'applied'}: ${patches.map(({ name }) => name).join(', ')}`);
}

async function upstreamFile(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(60000) });
  if (!response.ok) throw new Error(`CEF hook source ${url}: HTTP ${response.status}`);
  return Buffer.from(await response.arrayBuffer());
}

async function materialize(root, file, data) {
  const dest = path.join(root, file);
  await mkdir(path.dirname(dest), { recursive: true });
  await writeFile(dest, data);
}

// CEF carries its Chromium patches separately from the Chromium tag. Apply
// the hunks for the files our hooks touch in the order prescribed by patch.cfg.
async function overlayChromium(root, files) {
  if (files.length === 0) return;
  const config = await readFile(path.join(root, 'cef', 'patch', 'patch.cfg'), 'utf8');
  const entries = [...config.matchAll(/^ {2}\{\r?\n([^]*?)^ {2}\},?\r?$/gm)];
  if (entries.length === 0) throw new Error('CEF hook check could not read upstream patch order from patch.cfg');
  for (const [, entry] of entries) {
    const name = entry.match(/^\s*'name':\s*'([\w-]+)'/m)?.[1];
    if (!name) throw new Error(`CEF hook check could not read upstream patch entry:${entry}`);
    // These patches run in separate checkouts, such as V8 and Dawn.
    if (/^\s*'path':/m.test(entry)) continue;
    const input = (await readFile(path.join(root, 'cef', 'patch', 'patches', `${name}.patch`), 'utf8')).replace(/\r\n/g, '\n');
    const touched = files.filter(file => input.includes(`diff --git ${file} ${file}\n`));
    if (touched.length === 0) continue;
    if (/^\s*'condition':/m.test(entry)) {
      throw new Error(`CEF hook target overlaps conditional upstream patch ${name}; check both source variants`);
    }
    command('git', ['apply', '-p0', '--ignore-whitespace', ...touched.map(file => `--include=${file}`)], root, input);
  }
}

// The pin updater checks only the source slices it needs, without a full
// Chromium checkout, compiler or third-party target-platform SDKs.
export async function checkHooks(pin) {
  if (!/^\d+(\.\d+){3}$/.test(pin.chromiumVersion)) throw new Error(`Invalid Chromium version: ${pin.chromiumVersion}`);
  const root = await mkdtemp(path.join(os.tmpdir(), 'gormlin-cef-hooks-'));
  try {
    const archive = 'cef.tar.gz';
    const url = `https://codeload.github.com/chromiumembedded/cef/tar.gz/${cefCommit(pin)}`;
    await materialize(root, archive, await upstreamFile(url));
    await mkdir(path.join(root, 'cef'));
    const tar = process.platform === 'win32' ? path.join(process.env.SystemRoot ?? 'C:\\Windows', 'System32', 'tar.exe') : 'tar';
    command(tar, ['-xzf', archive, '-C', 'cef', '--strip-components', '1'], root);
    const patches = await patchSet();
    const files = new Set(['chrome/VERSION']);
    for (const { input } of patches) {
      for (const file of patchFiles(input, root)) {
        if (!file.startsWith('cef/')) files.add(file);
      }
    }
    const chromeBase = `https://raw.githubusercontent.com/chromium/chromium/${pin.chromiumVersion}`;
    await Promise.all([...files].map(async file => {
      await materialize(root, file, await upstreamFile(`${chromeBase}/${file}`));
    }));
    await requireSourceVersion(pin, root);
    await checkPopupHook(path.join(root, 'cef'));
    await checkSymbolExports(path.join(root, 'cef'));
    await overlayChromium(root, [...files]);
    applyPatches(root, patches, true);
    console.log(`CEF ${pin.cefVersion} source hooks verified: ${patches.map(({ name }) => name).join(', ')}`);
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}
