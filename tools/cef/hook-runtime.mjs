import { spawnSync } from 'node:child_process';
import { open, readFile } from 'node:fs/promises';
import path from 'node:path';

const hooks = ['cef_gormlin_set_extension_create_hooks', 'cef_gormlin_branding_snapshot'];
const libraries = {
  'windows-x64': 'libcef.dll',
  'macos-arm64': 'Chromium Embedded Framework.framework/Chromium Embedded Framework',
  'linux-x64': 'libcef.so',
};

export async function verifyHookDist(pin, platform, root) {
  const header = await readFile(path.join(root, 'include', 'cef_version.h'), 'utf8');
  const version = header.match(/^#define CEF_VERSION "([^"]+)"\s*$/m)?.[1];
  const want = `${pin.cefVersion}+chromium-${pin.chromiumVersion}`;
  if (version !== want) throw new Error(`Custom CEF distribution ${root}: expected ${want}, found ${version ?? 'no CEF_VERSION'}`);
  await verifyHookRuntime(platform, path.join(root, 'Release', libraries[platform]));
}

// PE export names are indexed by RVAs. Read just the headers and export table,
// avoiding a full libcef.dll read or dumping its large unwind tables.
async function windowsExports(binary) {
  const handle = await open(binary, 'r');
  async function read(count, offset) {
    const buffer = Buffer.alloc(count);
    const { bytesRead } = await handle.read(buffer, 0, count, offset);
    if (bytesRead !== count) throw new Error(`truncated PE file: ${binary}`);
    return buffer;
  }
  try {
    const dos = await read(64, 0);
    if (dos.toString('ascii', 0, 2) !== 'MZ') throw new Error(`missing PE DOS signature: ${binary}`);
    const pe = dos.readUInt32LE(60);
    const header = await read(144, pe);
    if (header.readUInt32LE(0) !== 0x4550 || header.readUInt16LE(4) !== 0x8664 ||
        header.readUInt16LE(24) !== 0x20b || header.readUInt16LE(20) < 120) {
      throw new Error(`expected PE32+ x64 runtime: ${binary}`);
    }
    const sections = await read(40 * header.readUInt16LE(6), pe + 24 + header.readUInt16LE(20));
    function fileOffset(rva, count) {
      for (let i = 0; i < sections.length; i += 40) {
        const offset = rva - sections.readUInt32LE(i + 12);
        if (offset >= 0 && offset + count <= sections.readUInt32LE(i + 16)) {
          return sections.readUInt32LE(i + 20) + offset;
        }
      }
      throw new Error(`invalid PE export RVA ${rva}: ${binary}`);
    }
    const rva = header.readUInt32LE(136);
    if (rva === 0) return new Set();
    const dir = await read(40, fileOffset(rva, 40));
    const namesSize = dir.readUInt32LE(24) * 4;
    const names = await read(namesSize, fileOffset(dir.readUInt32LE(32), namesSize));
    const seen = new Set();
    const length = Math.max(...hooks.map(name => name.length)) + 1;
    for (let i = 0; i < names.length; i += 4) {
      const target = names.readUInt32LE(i);
      const offset = fileOffset(target, 1);
      const name = Buffer.alloc(length);
      await handle.read(name, 0, name.length, offset);
      const end = name.indexOf(0);
      if (end >= 0) seen.add(name.toString('ascii', 0, end));
    }
    return seen;
  } finally {
    await handle.close();
  }
}

function nativeExports(platform, binary) {
  const flags = platform === 'macos-arm64' ? ['-gUj'] : ['-D', '--defined-only', '-j'];
  const { status, stdout, stderr, error } = spawnSync('nm', [...flags, binary], { encoding: 'utf8' });
  if (status !== 0) throw new Error(`nm ${binary}: ${stderr?.trim() || error || `exit ${status}`}`);
  return new Set(stdout.trim().split(/\r?\n/).map(name => name.replace(/^_/, '').split('@')[0]));
}

export async function verifyHookRuntime(platform, binary) {
  const exported = platform === 'windows-x64' ? await windowsExports(binary) : nativeExports(platform, binary);
  const missing = hooks.filter(name => !exported.has(name));
  if (missing.length) throw new Error(`CEF runtime ${binary} lacks Gormlin source hooks: ${missing.join(', ')}. Build CEF with tools/cef/patches; see tools/cef/README.md.`);
  console.log(`CEF ${platform} runtime hooks verified: ${hooks.join(', ')}`);
}
