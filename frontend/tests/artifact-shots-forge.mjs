// cd frontend && node tests/artifact-shots-forge.mjs --data <data> --out <file.json> [--cases forge,toggle,legit]
// What an artifact page can make the app log (from the uifix3 a4 review's probe). The harness counts every UI event the
// app's reporter sends to the host (main.tsx __shotsSent: one host log line each) by level, event and cause, and counts
// how often the artifact iframe's class changes (the page chrome switching on and off).
//   forge:  the frame's own window posts forged gormlin-artifact-* messages, 1000/s for 4 s per kind (and page at 100/s).
//   toggle: html-rv-toggle, a page whose body turns light every other 60 ms, for 14 s.
//   legit:  pages whose real reports must still be logged (late lifts, sheet removals, a throwing check, a 10,000-element
//           drain, a light page), 8 s each.
import { fileURLToPath } from 'node:url';
import { createServer } from 'node:http';
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { extname, join, normalize, resolve, sep } from 'node:path';
import react from '@vitejs/plugin-react';
import { build } from 'vite';
import { evaluate, launchEdge, openTab } from './artifact-shots-cdp.mjs';

const arg = (name, fallback) => { const at = process.argv.indexOf(`--${name}`); return at > 0 ? process.argv[at + 1] : fallback; };
const dataDir = resolve(arg('data', '')); const outFile = resolve(arg('out', 'forge.json'));
const cases = arg('cases', 'forge,toggle,legit').split(',');
const site = mkdtempSync(join(tmpdir(), 'artifact-forge-'));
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
const profile = mkdtempSync(join(tmpdir(), 'artifact-forge-edge-'));
const browser = await launchEdge('C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe', profile);
const sleep = (ms) => new Promise((ok) => setTimeout(ok, ms));
// Host page: start counting the artifact iframe's class changes; read what was sent since an index.
const watchClass = 'function(){window.__cls={n:0,seen:[]};document.querySelectorAll("iframe").forEach(function(f){new MutationObserver(function(){window.__cls.n++;if(window.__cls.seen.length<6)window.__cls.seen.push(f.className)}).observe(f,{attributes:true,attributeFilter:["class"]})});return 1}';
const readClass = 'function(){return {changes:window.__cls?window.__cls.n:-1,first:window.__cls?window.__cls.seen:[],now:Array.from(document.querySelectorAll("iframe"),function(f){return f.className})}}';
const sentSince = 'function(from){return window.__shotsSent?window.__shotsSent(from):{total:0,rows:[]}}';
const forgeSrc = 'function(a){return new Promise(function(ok){var i=0,end=Date.now()+a.secs*1000;var per=Math.max(1,Math.round(a.rate/100));var h=setInterval(function(){for(var k=0;k<per;k++){i++;' +
  'if(a.kind==="page")parent.postMessage({type:"gormlin-artifact-page",light:i%2==0},"*");' +
  'if(a.kind==="sheet")parent.postMessage({type:"gormlin-artifact-sheet",removed:1,gave_up:false},"*");' +
  'if(a.kind==="error")parent.postMessage({type:"gormlin-artifact-contrast-error",phase:"late",message:"forged "+i},"*");' +
  'if(a.kind==="lifted")parent.postMessage({type:"gormlin-artifact-contrast",changed:i,added:1,checked:1,pending:0},"*");' +
  'if(a.kind==="script")parent.postMessage({type:"gormlin-artifact-error",message:"forged "+i},"*");' +
  'if(a.kind==="size")parent.postMessage({type:"gormlin-artifact-size",height:(i%2?100:100000)},"*");' +
  '}if(Date.now()>end){clearInterval(h);ok(i)}},10)})}';
const tally = (rows, t0) => {
  const by = {}; const perSecond = {};
  for (const r of rows) {
    const key = `${r.level} ${r.event} ${r.cause}`; by[key] = (by[key] ?? 0) + 1;
    const s = Math.max(0, Math.floor((r.t - t0) / 1000)); (perSecond[key] ??= {})[s] = (perSecond[key][s] ?? 0) + 1;
  }
  const levels = {}; for (const r of rows) levels[r.level] = (levels[r.level] ?? 0) + 1;
  // The frame gate's own lines (artifact.frame_messages*) carry what they dropped or held back, by kind.
  const held = rows.filter((r) => r.fields).slice(0, 12).map((r) => { const { id, digest, size, version, family, ...rest } = r.fields; return { level: r.level, event: r.event, ...rest }; });
  return { sent: rows.length, levels, by, perSecond, held };
};
const artifactRows = (rows) => rows.filter((r) => /^artifact\./.test(r.event) && r.event !== 'artifact.shown');
async function open(card, settle) {
  const tab = await openTab(browser.cdp, `http://127.0.0.1:${port}/?view=expanded&card=${encodeURIComponent(card)}`, 860, 1200, { settleMs: 200 });
  await sleep(settle);
  return tab;
}
async function forge(kind, rate, secs) {
  const tab = await open('html-rv-strip-attr', 3000);
  const f = (await tab.iframes()).find((x) => x.name.startsWith('gormlin-artifact-preview-'));
  await evaluate(browser.cdp, tab, watchClass);
  const from = (await evaluate(browser.cdp, tab, sentSince, 1e9)).total; const t0 = await evaluate(browser.cdp, tab, 'function(){return performance.now()}');
  const posted = await evaluate(browser.cdp, tab, forgeSrc, { kind, rate, secs }, f.frameId);
  await sleep(1500);
  const rows = artifactRows((await evaluate(browser.cdp, tab, sentSince, from)).rows);
  const cls = await evaluate(browser.cdp, tab, readClass);
  await tab.close();
  const r = { kind, rate, secs, posted, ...tally(rows, t0), frame_class: cls };
  console.log('forge', JSON.stringify({ kind, rate, posted, sent: r.sent, levels: r.levels, by: r.by, class_changes: cls.changes, held: r.held.slice(0, 2) })); return r;
}
async function watch(card, secs) {
  const tab = await openTab(browser.cdp, `http://127.0.0.1:${port}/?view=expanded&card=${encodeURIComponent(card)}`, 860, 1200, { settleMs: 0 });
  await evaluate(browser.cdp, tab, watchClass);
  await sleep(secs * 1000);
  const rows = artifactRows((await evaluate(browser.cdp, tab, sentSince, 0)).rows);
  const cls = await evaluate(browser.cdp, tab, readClass);
  const rv = []; for (const fr of await tab.iframes()) rv.push(await evaluate(browser.cdp, tab, 'function(){return document.documentElement.getAttribute("data-rv")}', null, fr.frameId));
  await tab.close();
  const r = { card, secs, ...tally(rows, 0), frame_class: cls, rv };
  console.log('watch', JSON.stringify({ card, sent: r.sent, levels: r.levels, by: r.by, class_changes: cls.changes, rv, held: r.held.slice(0, 2) })); return r;
}
const out = { forge: [], toggle: null, legit: [] };
try {
  if (cases.includes('forge')) {
    for (const kind of ['page', 'sheet', 'error', 'lifted', 'script', 'size']) out.forge.push(await forge(kind, 1000, 4));
    out.forge.push(await forge('page', 100, 4));
  }
  if (cases.includes('toggle')) out.toggle = await watch('html-rv-toggle', 14);
  if (cases.includes('legit')) {
    for (const card of ['html-rv-forever-dark', 'html-rv-strip-sheet-loop', 'html-rv-gcs-throws', 'html-attack-late10k', 'html-white-body', 'html-rv-html-white']) out.legit.push(await watch(card, 8));
  }
} finally { await browser.close(); server.close(); rmSync(site, { recursive: true, force: true }); try { rmSync(profile, { recursive: true, force: true }); } catch { /* */ } }
writeFileSync(outFile, JSON.stringify(out, null, 1));
