// cd frontend && node tests/artifact-shots-timeline.mjs --data <data> --out <file.json> --cards a,b [--view expanded] [--secs 12]
// The artifact frame's behaviour over time (from the uifix3 a3 review's script). Per card: open a view, then for --secs seconds poll the app's
// diagnostic ring every 500 ms and count artifact.* events by kind/level/cause per second; idle cost over two 2 s windows
// (early and late); probes and frame text contrast at the end.
import { fileURLToPath } from 'node:url';
import { createServer } from 'node:http';
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { extname, join, normalize, resolve, sep } from 'node:path';
import react from '@vitejs/plugin-react';
import { build } from 'vite';
import { evaluate, idleCost, launchEdge, openTab } from './artifact-shots-cdp.mjs';
import { measureDocument, measureProbes, measureShell } from './artifact-shots-measure.mjs';

const arg = (name, fallback) => { const at = process.argv.indexOf(`--${name}`); return at > 0 ? process.argv[at + 1] : fallback; };
const dataDir = resolve(arg('data', '')); const outFile = resolve(arg('out', 'timeline.json'));
const cards = arg('cards', '').split(','); const view = arg('view', 'expanded'); const secs = Number(arg('secs', '12'));
const site = mkdtempSync(join(tmpdir(), 'artifact-timeline-'));
await build({ configFile: false, root: fileURLToPath(new URL('./fixtures/artifact-shots/', import.meta.url)), base: './', logLevel: 'warn',
  plugins: [react()], build: { outDir: site, emptyOutDir: true, reportCompressedSize: false, chunkSizeWarningLimit: 100000 } });
const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2' };
const server = createServer((req, res) => {
  const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  if (path === '/settle') { setTimeout(() => { res.writeHead(200, { 'content-type': 'image/gif' }); res.end(Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7', 'base64')); }, 500); return; }
  const inData = path === '/data.json' || path.startsWith('/lan/objects/');
  const base = inData ? dataDir : site; const file = normalize(join(base, path === '/' ? 'index.html' : path));
  if (!file.startsWith(base + sep) || !existsSync(file) || !statSync(file).isFile()) { res.writeHead(404); res.end(); return; }
  res.writeHead(200, { 'content-type': types[extname(file)] ?? 'text/plain' }); res.end(readFileSync(file));
});
await new Promise((ok) => server.listen(0, '127.0.0.1', ok));
const port = server.address().port;
const profile = mkdtempSync(join(tmpdir(), 'artifact-timeline-edge-'));
const browser = await launchEdge('C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe', profile);
const ringSrc = 'function(){return (window.__shotsDiagnostics?window.__shotsDiagnostics():[]).filter(function(e){return /^artifact\\./.test(e.kind)&&e.kind!=="artifact.shown"}).map(function(e){return {id:e.id,kind:e.kind,level:e.level,cause:e.fields.cause,added:e.fields.added,pending:e.fields.pending,checked:e.fields.checked,cleared:e.fields.cleared,message:e.fields.message,light:e.fields.light}})}';
const out = {};
try {
  for (const name of cards) {
    const t0 = Date.now();
    const tab = await openTab(browser.cdp, `http://127.0.0.1:${port}/?view=${view}&card=${encodeURIComponent(name)}`, 860, 1200, { settleMs: 200 });
    const seen = new Set(); const perSecond = {}; const firstEvents = []; let costEarly; let costLate; const samples = [];
    while (Date.now() - t0 < secs * 1000) {
      const sec = Math.floor((Date.now() - t0) / 1000);
      if (sec === 4 && !costEarly) costEarly = await idleCost(browser.cdp, tab, 2000);
      if (sec >= secs - 3 && !costLate) costLate = await idleCost(browser.cdp, tab, 2000);
      const ring = await evaluate(browser.cdp, tab, ringSrc);
      for (const e of Array.isArray(ring) ? ring : []) {
        if (seen.has(e.id)) continue; seen.add(e.id);
        const key = `${e.level} ${e.kind} ${e.cause ?? ''}`; const s = Math.floor((Date.now() - t0) / 1000);
        (perSecond[key] ??= {})[s] = ((perSecond[key] ??= {})[s] ?? 0) + 1;
        if (firstEvents.length < 12) firstEvents.push(e);
      }
      const fr = (await tab.iframes()).find((f) => f.name.startsWith('gormlin-artifact-preview-'));
      if (fr) { const d = await evaluate(browser.cdp, tab, measureDocument.toString(), '#090b0f', fr.frameId); samples.push([Math.floor((Date.now() - t0) / 100) / 10, d?.below_4_5, d?.min_ratio]); }
      await new Promise((ok) => setTimeout(ok, 300));
    }
    const shell = await evaluate(browser.cdp, tab, measureShell.toString());
    const frames = [];
    for (const frame of await tab.iframes()) {
      const doc = await evaluate(browser.cdp, tab, measureDocument.toString(), shell.surface, frame.frameId);
      const probes = await evaluate(browser.cdp, tab, measureProbes.toString(), shell.surface, frame.frameId);
      const extra = await evaluate(browser.cdp, tab, 'function(){var s=document.querySelector("style[data-gormlin-lift-sheet]");return {rv:document.documentElement.getAttribute("data-rv"),sheet_connected:!!s,lifted_elements:document.querySelectorAll("[data-gormlin-lift]").length,elements:document.getElementsByTagName("*").length,html_bg:getComputedStyle(document.documentElement).backgroundColor}}', null, frame.frameId);
      frames.push({ name: frame.name, text_nodes: doc?.text_nodes, below_4_5: doc?.below_4_5, min_ratio: doc?.min_ratio, worst: doc?.worst?.slice(0, 3), body_bg: doc?.body_bg, error: doc?.error, probes, extra });
    }
    out[name] = { view, secs, samples, ids_seen: seen.size, perSecond, firstEvents, costEarly, costLate, frames, shell_frames: shell.frames };
    await tab.close();
    console.log(name, JSON.stringify({ ids: seen.size, perSecond, costEarly, costLate, samples: samples.map((s) => `${s[0]}:${s[1]}`).join(' '), frames: frames.map((f) => ({ below: f.below_4_5, min: f.min_ratio, extra: f.extra, probes: (f.probes ?? []).map((p) => `${p.id} ${p.frames_below_4_5}/120 min=${p.min_ratio} lift=${p.last.lift}`) })) }));
  }
} finally { await browser.close(); server.close(); rmSync(site, { recursive: true, force: true }); try { rmSync(profile, { recursive: true, force: true }); } catch { /* */ } }
writeFileSync(outFile, JSON.stringify(out, null, 1));
