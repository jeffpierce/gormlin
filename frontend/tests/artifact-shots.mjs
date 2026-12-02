// Draws every artifact surface (collapsed chat row, expanded row, Artifacts tab, Board slot) for every witness fixture
// with the app's real components and stylesheets in headless Edge, saves one PNG per surface per fixture, and writes
// measurements.json beside them (artifact-shots-measure.mjs: text contrast inside each artifact frame and in the shell,
// frame surfaces, sheet cell wrapping and scrolling, code gutters, empty code blocks, white pixels).
//   go run ./tools/artifactshots -out <data> [-legacy <teapot-artifact-lines.jsonl>]
//   cd frontend && node tests/artifact-shots.mjs --data <data> --shots <dir> [--only svg,legacy-teapot] [--views tab,board]
//     [--navigation cancel|allow] [--contact sheet.png --contact-files a--tab.png,b--tab.png [--contact-cols 3] [--contact-only]]
// Views: collapsed, expanded, tab, board, board-artifact (the default five), board-change, expanded-two-blocks.
// Artifact frames navigate as in the app: the harness cancels any navigation away from about:srcdoc in a frame named
// gormlin-artifact-preview-* and tells the page, as the CEF shell does (artifact-shots-cdp.mjs). --navigation allow
// lets it go (what the harness did before). The page is served on a free loopback port only while the shots run;
// Edge resolves nothing but loopback, so a fixture that reaches for the network is refused.
// A frame element marked data-shots-click is clicked with the mouse before measuring (text a page reveals on a click),
// and the tab's idle script/task time over 2 s is recorded for it; the pdf fixture's viewer zoom is measured (measureZoom).
// --contact writes one PNG holding the named shots as a labelled grid (to look at many views as one image).
import { fileURLToPath } from 'node:url';
import { createServer } from 'node:http';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { extname, join, normalize, resolve, sep } from 'node:path';
import react from '@vitejs/plugin-react';
import { build } from 'vite';
import { clickMarked, evaluate, idleCost, launchEdge, openTab, screenshot } from './artifact-shots-cdp.mjs';
import { measureDocument, measureProbes, measureShell, measureZoom, whiteArea } from './artifact-shots-measure.mjs';

const arg = (name, fallback) => { const at = process.argv.indexOf(`--${name}`); return at > 0 ? process.argv[at + 1] : fallback; };
const dataDir = resolve(arg('data', ''));
const shotsDir = resolve(arg('shots', ''));
const contactOnly = process.argv.includes('--contact-only');
if (!contactOnly && !existsSync(join(dataDir, 'data.json'))) throw new Error(`no data.json in ${dataDir}; run go run ./tools/artifactshots first`);
const edge = arg('edge', 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe');
const sizes = { collapsed: [860, 760], expanded: [860, 1200], tab: [1280, 860], board: [680, 900], 'board-change': [680, 900], 'board-artifact': [680, 900], 'expanded-two-blocks': [860, 1200] };
const views = (arg('views', '') || 'collapsed,expanded,tab,board,board-artifact').split(',');
const navigation = arg('navigation', 'cancel');

const site = mkdtempSync(join(tmpdir(), 'artifact-shots-'));
if (!contactOnly) {
  await build({ configFile: false, root: fileURLToPath(new URL('./fixtures/artifact-shots/', import.meta.url)), base: './', logLevel: 'warn',
    plugins: [react()], build: { outDir: site, emptyOutDir: true, reportCompressedSize: false, chunkSizeWarningLimit: 100000 } });
}

const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png' };
function objectType(bytes) {
  const head = bytes.subarray(0, 64).toString('latin1');
  if (head.startsWith('\x89PNG')) return 'image/png';
  if (head.startsWith('RIFF')) return 'audio/wav';
  if (head.slice(4, 8) === 'ftyp') return 'video/mp4';
  if (/^\s*(<\?xml|<svg)/.test(head)) return 'image/svg+xml';
  return 'text/plain; charset=utf-8';
}
const pngSize = (file) => { const b = readFileSync(file); return [b.readUInt32BE(16), b.readUInt32BE(20)]; };
const escape = (text) => text.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
const settleMs = Number(arg('settle', '3000'));
let contactPage = '';
const server = createServer((req, res) => {
  const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  if (path === '/settle') { setTimeout(() => { res.writeHead(200, { 'content-type': 'image/gif' }); res.end(Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', 'base64')); }, settleMs); return; }
  if (path === '/contact') { res.writeHead(200, { 'content-type': 'text/html' }); res.end(contactPage); return; }
  const inData = path === '/data.json' || path.startsWith('/lan/objects/');
  const inShots = path.startsWith('/shots/');
  const base = inShots ? shotsDir : inData ? dataDir : site;
  const file = normalize(join(base, inShots ? path.slice(7) : path === '/' ? 'index.html' : path));
  if (!file.startsWith(base + sep) || !existsSync(file) || !statSync(file).isFile()) { res.writeHead(404); res.end(); return; }
  const bytes = readFileSync(file);
  res.writeHead(200, { 'content-type': path.startsWith('/lan/objects/') ? objectType(bytes) : types[extname(file)] ?? 'application/octet-stream' });
  res.end(bytes);
});
await new Promise((ok) => server.listen(0, '127.0.0.1', ok));
const port = server.address().port;

mkdirSync(shotsDir, { recursive: true });
const profile = mkdtempSync(join(tmpdir(), 'artifact-shots-edge-'));
const browser = await launchEdge(edge, profile);
const measurementsFile = join(shotsDir, 'measurements.json');
const measurements = existsSync(measurementsFile) ? JSON.parse(readFileSync(measurementsFile, 'utf8')) : {};
let made = 0;
try {
  const data = contactOnly ? { cards: [] } : JSON.parse(readFileSync(join(dataDir, 'data.json'), 'utf8'));
  const only = arg('only', '');
  const cards = data.cards.map((card) => card.name).filter((name) => !only || only.split(',').includes(name));
  for (const name of cards) for (const view of views) {
    const [width, height] = sizes[view];
    const tab = await openTab(browser.cdp, `http://127.0.0.1:${port}/?view=${view}&card=${encodeURIComponent(name)}`, width, height, { navigation, settleMs: settleMs + 600 });
    // A page that reveals text on a click (data-shots-click) is clicked, then given time to re-check its colors.
    const clicked = await clickMarked(browser.cdp, tab);
    if (clicked.length) await new Promise((ok) => setTimeout(ok, 900));
    const cost = clicked.length || name.startsWith('html-attack') ? await idleCost(browser.cdp, tab, 2000) : undefined;
    const zoom = name === 'pdf' ? await evaluate(browser.cdp, tab, measureZoom.toString()) : undefined;
    const shell = await evaluate(browser.cdp, tab, measureShell.toString());
    const frames = [];
    for (const frame of await tab.iframes()) {
      const row = { name: frame.name };
      try { Object.assign(row, await evaluate(browser.cdp, tab, measureDocument.toString(), shell.surface, frame.frameId)); } catch (cause) { row.error = String(cause.message ?? cause); }
      // Probed elements (attack pages): contrast in each of 120 animation frames.
      try { const probes = await evaluate(browser.cdp, tab, measureProbes.toString(), shell.surface, frame.frameId); if (probes) row.probes = probes; } catch (cause) { row.probes_error = String(cause.message ?? cause); }
      frames.push(row);
    }
    const png = await screenshot(browser.cdp, tab);
    const out = join(shotsDir, `${name}--${view}.png`);
    writeFileSync(out, png);
    measurements[`${name}--${view}`] = { navigation, blocked: tab.blocked, allowed: tab.allowed, clicked, cost, zoom, pixels: whiteArea(png), frames, shell,
      shell_text: await evaluate(browser.cdp, tab, measureDocument.toString(), shell.surface) };
    await tab.close();
    made += 1;
  }
  if (made) writeFileSync(measurementsFile, JSON.stringify(measurements, null, 1));
  const contact = arg('contact', '');
  if (contact) {
    const files = arg('contact-files', '').split(',').filter(Boolean); const cols = Number(arg('contact-cols', '3')); const cell = Number(arg('contact-width', '420'));
    const cellsHigh = files.map((file) => { const [w, h] = pngSize(join(shotsDir, file)); return Math.round((h * cell) / w) + 22; });
    let height = 0; for (let i = 0; i < files.length; i += cols) height += Math.max(...cellsHigh.slice(i, i + cols)) + 8;
    contactPage = `<!doctype html><body style="margin:0;background:#444;font:13px sans-serif;color:#fff"><div style="display:grid;grid-template-columns:repeat(${cols},${cell}px);gap:8px 6px;align-items:start">`
      + files.map((file) => `<figure style="margin:0"><figcaption style="height:20px;overflow:hidden">${escape(file)}</figcaption><img style="display:block;width:${cell}px" src="/shots/${encodeURIComponent(file)}"></figure>`).join('') + '</div></body>';
    const tab = await openTab(browser.cdp, `http://127.0.0.1:${port}/contact`, cols * (cell + 6), Math.max(200, height), { settleMs: 800 });
    writeFileSync(resolve(shotsDir, contact), await screenshot(browser.cdp, tab));
    await tab.close();
    console.log(`artifact shots: contact sheet ${resolve(shotsDir, contact)} (${files.length} shots)`);
  }
} finally {
  await browser.close();
  server.close();
  rmSync(site, { recursive: true, force: true });
  try { rmSync(profile, { recursive: true, force: true }); } catch { /* Edge may still hold its profile for a moment */ }
}
console.log(`artifact shots: ${made} PNGs and ${made ? measurementsFile : 'no measurements'} in ${shotsDir}`);
