#!/usr/bin/env node
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const pin = JSON.parse(await readFile(path.join(here, 'pin.json'), 'utf8'));

function valueAt(root, dotted) {
  return dotted.split('.').reduce((value, key) => value?.[key], root);
}

function cacheRoot(platform) {
  const template = pin.sdkCacheRoots?.[platform];
  if (!template) throw new Error(`No SDK cache root is configured for ${platform}`);
  if (platform === 'windows-x64') {
    const local = process.env.LOCALAPPDATA;
    if (!local) throw new Error('LOCALAPPDATA is required to resolve the Windows CEF SDK cache');
    return template.replace('%LOCALAPPDATA%', local.replace(/[\\/]+$/, ''));
  }
  const home = process.env.HOME;
  if (!home) throw new Error('HOME is required to resolve the CEF SDK cache');
  return template.replace('$HOME', home.replace(/[\\/]+$/, ''));
}

function sdkCachePath(platform) {
  const item = pin.platforms[platform];
  if (!item) throw new Error(`Unknown CEF platform: ${platform}`);
  return path.join(cacheRoot(platform), item.artifact);
}

async function digest(file, algorithm) {
  return createHash(algorithm).update(await readFile(file)).digest('hex');
}

function fail(message) {
  console.error(message);
  process.exitCode = 1;
}

async function getText(url) {
  const response = await fetch(url, {
    headers: { 'user-agent': 'Gormlin-CEF-Maintenance/1' },
    signal: AbortSignal.timeout(10000),
  });
  if (!response.ok) throw new Error(`${url}: HTTP ${response.status}`);
  return response.text();
}

function htmlText(value) {
  return value.replace(/<[^>]*>/g, ' ').replace(/&amp;/g, '&').replace(/&quot;/g, ' ').replace(/&#39;|&apos;/g, "'").replace(/&nbsp;/g, ' ').replace(/\s+/g, ' ').trim();
}

async function reviewOnline() {
  const date = new Date().toISOString().slice(0, 10);
  console.log(`Read-only CEF maintenance review: ${date}`);
  console.log(`Pinned: CEF ${pin.cefVersion} / Chromium ${pin.chromiumVersion} / API ${pin.apiVersion}`);
  const indexURL = pin.advisoryReview.sources[0];
  try {
    const raw = await getText(indexURL);
    const decoded = raw.replace(/%2b/gi, '+');
    const pattern = /cef_binary_(\d+\.\d+\.\d+)\+g([a-f0-9]+)\+chromium-(\d+\.\d+\.\d+\.\d+)_(windows64|macosarm64|linux64)_minimal/g;
    const builds = new Map();
    for (const match of decoded.matchAll(pattern)) {
      const key = `${match[1]}+g${match[2]}+chromium-${match[3]}`;
      const item = builds.get(key) ?? { cef: match[1], chromium: match[3], targets: new Set() };
      item.targets.add(match[4]);
      builds.set(key, item);
    }
    const current = `${pin.cefVersion}+chromium-${pin.chromiumVersion}`;
    const candidates = [...builds.entries()].filter(([key, item]) => key !== current && item.targets.size === 3)
      .sort((a, b) => b[1].cef.localeCompare(a[1].cef, undefined, { numeric: true }));
    console.log(`Official CEF build index retrieved: ${indexURL} (${Buffer.byteLength(raw)} bytes).`);
    if (candidates.length) {
      console.log('Other CEF lines with all three target artifact names (discovery only; checksums/compatibility not qualified):');
      for (const [, item] of candidates.slice(0, 8)) console.log(`  CEF ${item.cef} / Chromium ${item.chromium}`);
    } else {
      console.log('No alternate common Windows/macOS/Linux minimal artifact line was recognized in the official index.');
    }
  } catch (error) {
    console.log(`CEF build-index check unavailable: ${error.message}`);
  }

  const archiveURL = pin.advisoryReview.sources[2];
  try {
    const archive = await getText(archiveURL);
    const links = [];
    for (const match of archive.matchAll(/<a\b[^>]*href=["']([^"']+)["'][^>]*>([\s\S]*?)<\/a>/gi)) {
      if (/Stable Channel Update for Desktop/i.test(htmlText(match[2]))) links.push(new URL(match[1], archiveURL).href);
    }
    if (!links.length) throw new Error('no desktop stable post link recognized');
    const bulletinURL = links[0];
    const bulletin = htmlText(await getText(bulletinURL));
    const version = bulletin.match(/Chrome\s+(\d+\.\d+\.\d+\.\d+)\s*\(Linux\)/i)?.[1];
    const count = bulletin.match(/This update includes\s+(\d+) security fixes/i)?.[1];
    const cves = [...new Set(bulletin.match(/CVE-\d{4}-\d+/g) ?? [])];
    console.log(`Latest recognized Google Chrome desktop stable post: ${bulletinURL}`);
    console.log(`  Linux version: ${version ?? 'not parsed'}; listed security fixes: ${count ?? 'not parsed'}`);
    console.log(`  Visible CVE identifiers: ${cves.length ? cves.slice(0, 20).join(', ') : 'none parsed'}`);
  } catch (error) {
    console.log(`Chrome Stable bulletin check unavailable: ${error.message}`);
  }
  console.log('Advisory disposition: OPEN. Review upstream changes for CEF inclusion and CVE applicability; Chrome release data alone is not a CEF vulnerability finding.');
  console.log(`A4-01: ${pin.qualification.status}. No update or qualification decision was made by this command.`);
}

const [command, ...args] = process.argv.slice(2);
if (command === 'get') {
  const key = args.length === 1 ? args[0] : `platforms.${args[0]}.${args[1]}`;
  const value = valueAt(pin, key);
  if (value === undefined || value === null || typeof value === 'object') {
    fail(`Unknown scalar pin field: ${key}`);
  } else {
    process.stdout.write(`${value}\n`);
  }
} else if (command === 'report') {
  console.log(`CEF ${pin.cefVersion}; Chromium ${pin.chromiumVersion}; CEF API ${pin.apiVersion}`);
  console.log('SDK cache roots (each artifact is a separate immutable directory):');
  for (const [platform, root] of Object.entries(pin.sdkCacheRoots ?? {})) console.log(`  ${platform}: ${root}`);
  for (const [platform, item] of Object.entries(pin.platforms)) {
    console.log(`${platform}: ${item.artifact}`);
    console.log(`  archive: ${item.archive} (${item.archiveBytes} bytes)`);
    console.log(`  SHA-1: ${item.checksums.sha1}`);
    console.log(`  SHA-256: ${item.checksums.sha256}`);
    console.log(`  notices: LICENSE ${item.notices.license.sha256}; CREDITS ${item.notices.credits.sha256}`);
  }
  console.log(`Advisory review: ${pin.advisoryReview.status} — ${pin.advisoryReview.reason}`);
  console.log(`A4-01 qualification: ${pin.qualification.status} — ${pin.qualification.reason}`);
  console.log('No security applicability, release qualification, or input-trust result is inferred by this report.');
  console.log('Review sources:');
  for (const source of pin.advisoryReview.sources) console.log(`  ${source}`);
} else if (command === 'review') {
  await reviewOnline();
} else if (command === 'sdk-cache-path') {
  const [platform] = args;
  try {
    process.stdout.write(`${sdkCachePath(platform)}\n`);
  } catch (error) {
    fail(error.message);
  }
} else if (command === 'cache-salt') {
  const [platform] = args;
  const item = pin.platforms[platform];
  if (!item) {
    fail(`Unknown CEF platform: ${platform}`);
  } else {
    process.stdout.write(`GORMLIN_CEF_PIN_${item.checksums.sha256.toUpperCase()}\n`);
  }
} else if (command === 'verify-sdk') {
  const [platform, sdkRoot] = args;
  const item = pin.platforms[platform];
  if (!item || !sdkRoot) {
    fail('Usage: pin.mjs verify-sdk <windows-x64|macos-arm64|linux-x64> <sdk-root>');
  } else {
    const root = path.resolve(sdkRoot);
    const marker = (await readFile(path.join(root, '.pin'), 'utf8')).trim();
    if (marker !== item.artifact) fail(`SDK marker mismatch: expected ${item.artifact}; found ${marker}`);
    const archiveMarker = (await readFile(path.join(root, '.archive.sha256'), 'utf8')).trim().toLowerCase();
    if (archiveMarker !== item.checksums.sha256) fail(`SDK archive marker mismatch: expected ${item.checksums.sha256}; found ${archiveMarker}`);
    const versions = await readFile(path.join(root, 'include', 'cef_api_versions.h'), 'utf8');
    const match = versions.match(/^#define\s+CEF_API_VERSION_LAST\s+CEF_API_VERSION_(\d+)\s*$/m);
    if (!match || Number(match[1]) !== pin.apiVersion) {
      fail(`SDK API version mismatch: expected LAST ${pin.apiVersion}; found ${match?.[1] ?? 'missing'}`);
    }
    for (const notice of Object.values(item.notices)) {
      const file = path.join(root, notice.path);
      const actual = await digest(file, 'sha256');
      const bytes = (await readFile(file)).length;
      if (actual !== notice.sha256 || bytes !== notice.bytes) {
        fail(`${notice.path} mismatch: expected ${notice.bytes} bytes ${notice.sha256}; got ${bytes} bytes ${actual}`);
      }
    }
    if (!process.exitCode) console.log(`SDK verified: ${platform} ${item.artifact}; API ${pin.apiVersion}; notices match manifest`);
  }
} else if (command === 'verify-archive') {
  const [platform, archive] = args;
  const item = pin.platforms[platform];
  if (!item || !archive) {
    fail('Usage: pin.mjs verify-archive <windows-x64|macos-arm64|linux-x64> <archive>');
  } else {
    const file = path.resolve(archive);
    const bytes = (await readFile(file)).length;
    const sha1 = await digest(file, 'sha1');
    const sha256 = await digest(file, 'sha256');
    if (bytes !== item.archiveBytes || sha1 !== item.checksums.sha1 || sha256 !== item.checksums.sha256) {
      fail(`Archive mismatch: expected ${item.archiveBytes} bytes SHA-1 ${item.checksums.sha1} SHA-256 ${item.checksums.sha256}; got ${bytes} bytes SHA-1 ${sha1} SHA-256 ${sha256}`);
    } else {
      console.log(`Archive verified: ${platform} ${bytes} bytes SHA-1 ${sha1} SHA-256 ${sha256}`);
    }
  }
} else {
  fail('Usage: pin.mjs <report|review|get|sdk-cache-path|cache-salt|verify-sdk|verify-archive> ...');
}
