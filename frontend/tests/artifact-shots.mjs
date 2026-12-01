// Draws every artifact surface (collapsed chat row, expanded row, Artifacts tab, Board slot) for every witness fixture
// with the app's real components and stylesheets, and saves one PNG per surface per fixture with headless Edge.
//   go run ./tools/artifactshots -out <data> [-legacy <teapot-artifact-lines.jsonl>]
//   cd frontend && node tests/artifact-shots.mjs --data <data> --shots <dir> [--only svg,legacy-teapot] [--views tab,board]
// Views: collapsed, expanded, tab, board, board-artifact (the default five), board-change, expanded-two-blocks.
// --console prints the page's console lines (why a surface drew nothing).
// The page is served on a free loopback port only while the shots run; Edge resolves nothing but loopback, so a fixture
// that reaches for the network (hostile.html) is refused instead of loading a remote page.
import { fileURLToPath } from 'node:url';
import { createServer } from 'node:http';
import { execFile } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { extname, join, normalize, resolve, sep } from 'node:path';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const arg = (name, fallback) => { const at = process.argv.indexOf(`--${name}`); return at > 0 ? process.argv[at + 1] : fallback; };
const dataDir = resolve(arg('data', ''));
const shotsDir = resolve(arg('shots', ''));
if (!existsSync(join(dataDir, 'data.json'))) throw new Error(`no data.json in ${dataDir}; run go run ./tools/artifactshots first`);
const edge = arg('edge', 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe');
const sizes = { collapsed: [860, 760], expanded: [860, 1200], tab: [1280, 860], board: [680, 900], 'board-change': [680, 900], 'board-artifact': [680, 900], 'expanded-two-blocks': [860, 1200] };
const views = (arg('views', '') || 'collapsed,expanded,tab,board,board-artifact').split(',');

const site = mkdtempSync(join(tmpdir(), 'artifact-shots-'));
await build({ configFile: false, root: fileURLToPath(new URL('./fixtures/artifact-shots/', import.meta.url)), base: './', logLevel: 'warn',
  plugins: [react()], build: { outDir: site, emptyOutDir: true, reportCompressedSize: false, chunkSizeWarningLimit: 100000 } });

const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml' };
function objectType(bytes) {
  const head = bytes.subarray(0, 64).toString('latin1');
  if (head.startsWith('\x89PNG')) return 'image/png';
  if (head.startsWith('RIFF')) return 'audio/wav';
  if (head.slice(4, 8) === 'ftyp') return 'video/mp4';
  if (/^\s*(<\?xml|<svg)/.test(head)) return 'image/svg+xml';
  return 'text/plain; charset=utf-8';
}
const settleMs = Number(arg('settle', '3000'));
const server = createServer((req, res) => {
  const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  if (path === '/settle') { setTimeout(() => { res.writeHead(200, { 'content-type': 'image/gif' }); res.end(Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', 'base64')); }, settleMs); return; }
  const inData = path === '/data.json' || path.startsWith('/lan/objects/');
  const base = inData ? dataDir : site;
  const file = normalize(join(base, path === '/' ? 'index.html' : path));
  if (!file.startsWith(base + sep) || !existsSync(file) || !statSync(file).isFile()) { res.writeHead(404); res.end(); return; }
  const bytes = readFileSync(file);
  res.writeHead(200, { 'content-type': path.startsWith('/lan/objects/') ? objectType(bytes) : types[extname(file)] ?? 'application/octet-stream' });
  res.end(bytes);
});
await new Promise((ok) => server.listen(0, '127.0.0.1', ok));
const port = server.address().port;

const data = JSON.parse(readFileSync(join(dataDir, 'data.json'), 'utf8'));
const only = arg('only', '');
const cards = data.cards.map((card) => card.name).filter((name) => !only || only.split(',').includes(name));
mkdirSync(shotsDir, { recursive: true });
const profile = mkdtempSync(join(tmpdir(), 'artifact-shots-edge-'));
let made = 0;
try {
  for (const name of cards) for (const view of views) {
    const [width, height] = sizes[view];
    const out = join(shotsDir, `${name}--${view}.png`);
    // One Edge at a time; this process keeps serving the page while Edge draws it. Real time, not --virtual-time-budget
    // (under it the shot was taken before React drew the height a frame's last message asked for): the page's load event
    // waits for /settle, and Edge shoots at load.
    await new Promise((ok, fail) => {
      const args = ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--no-first-run', '--mute-audio', `--user-data-dir=${profile}`,
        '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1', `--window-size=${width},${height}`, '--timeout=20000',
        ...(process.argv.includes('--console') ? ['--enable-logging=stderr', '--v=0'] : []),
        `--screenshot=${out}`, `http://127.0.0.1:${port}/?view=${view}&card=${encodeURIComponent(name)}`];
      execFile(edge, args, { timeout: 60000 }, (error, _out, err) => {
        // --console: the page's console lines, to see why a surface drew nothing.
        if (process.argv.includes('--console')) for (const line of String(err).split('\n')) if (/CONSOLE|Uncaught/.test(line)) console.log(`${name} ${view}: ${line}`);
        if (error) fail(error); else ok();
      });
    });
    if (!existsSync(out)) throw new Error(`Edge wrote no screenshot for ${name} ${view}`);
    made += 1;
  }
} finally {
  server.close();
  rmSync(site, { recursive: true, force: true });
  try { rmSync(profile, { recursive: true, force: true }); } catch { /* Edge may still hold its profile for a moment */ }
}
console.log(`artifact shots: ${made} PNGs in ${shotsDir}`);
