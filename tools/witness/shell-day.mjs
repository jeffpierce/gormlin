// Scratch branch only. A day in one long chat, run fast against the packaged app, with the memory of the app's own window
// (its shell page) read as it goes. All text is made up.
//   node tools/witness/shell-day.mjs --pkg <dir with gormlin> --out <dir> --turns 400 --minutes 90
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { startXvfb, startApp, HostLog, sleep, freePort, sentTo, committedTurnOf } from './lib.mjs';
import { startMockModel } from './mock-model.mjs';
import { setupShown, setupWalk, composer } from './first-day.mjs';
import { connectModel, fullTier } from './local-model.mjs';
import { sendPrompt } from './scenarios.mjs';
import { analyse } from './heap.mjs';

const win = process.platform === 'win32';
const arg = (name, dflt) => { const i = process.argv.indexOf(`--${name}`); return i < 0 ? dflt : process.argv[i + 1]; };
const pkg = path.resolve(arg('pkg'));
const out = path.resolve(arg('out'));
const TURNS = Number(arg('turns', 400));
const MINUTES = Number(arg('minutes', 90));
const dataRoot = path.join(os.homedir(), 'witness-shell-day');
fs.rmSync(dataRoot, { recursive: true, force: true });
fs.mkdirSync(out, { recursive: true });

// ---- made-up files the agent reads
const work = path.join(os.homedir(), 'witness-shell-files');
fs.rmSync(work, { recursive: true, force: true });
fs.mkdirSync(work, { recursive: true });
let seed = 7;
const rnd = () => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed / 0x7fffffff; };
const WORDS = 'river stone paper window cloud engine garden metal silver number letter market bridge winter summer yellow orange circle square answer question morning evening travel kitchen music silent rapid gentle broken steady'.split(' ');
const line = (n) => Array.from({ length: n }, () => WORDS[Math.floor(rnd() * WORDS.length)]).join(' ');
const text = (bytes) => { let s = ''; while (s.length < bytes) s += `${line(6 + Math.floor(rnd() * 14))}\n`; return s; };
const crcTable = Array.from({ length: 256 }, (_, n) => { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; return c >>> 0; });
const crc = (b) => { let c = 0xffffffff; for (const x of b) c = crcTable[(c ^ x) & 255] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
const chunk = (type, data) => { const h = Buffer.alloc(8); h.writeUInt32BE(data.length); h.write(type, 4); const t = Buffer.alloc(4); t.writeUInt32BE(crc(Buffer.concat([h.subarray(4), data]))); return Buffer.concat([h, data, t]); };
function png(w, h) {
  const raw = Buffer.alloc((w * 3 + 1) * h);
  const base = [rnd() * 200, rnd() * 200, rnd() * 200];
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
    const i = y * (w * 3 + 1) + 1 + x * 3, block = ((x >> 5) * 7 + (y >> 4) * 13 + (y > 200 ? rnd() * 12 : 0)) & 63;
    raw[i] = base[0] + block; raw[i + 1] = base[1] + block; raw[i + 2] = base[2] + (x & 31);
  }
  const head = Buffer.alloc(13); head.writeUInt32BE(w); head.writeUInt32BE(h, 4); head[8] = 8; head[9] = 2;
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('IDAT', zlib.deflateSync(raw, { level: 1 })), chunk('IEND', Buffer.alloc(0))]);
}
for (let i = 0; i < 40; i++) fs.writeFileSync(path.join(work, `text-${i}.txt`), text([800, 2500, 6000, 12000, 30000, 100000][i % 6]));
const pictures = Math.ceil(TURNS / 2) + 2;
for (let i = 0; i < pictures; i++) fs.writeFileSync(path.join(work, `picture-${i}.png`), png(1600, 1000));
fs.writeFileSync(path.join(work, 'say.mjs'), `import fs from 'node:fs';\nconst t = fs.readFileSync(new URL('./text-' + process.argv[2] + '.txt', import.meta.url), 'utf8');\nif (process.argv[3]) await new Promise((r) => setTimeout(r, Number(process.argv[3])));\nprocess.stdout.write(t);\n`);
process.env.WITNESS_DAY_DIR = work.replaceAll('\\', '/');
console.log(`files ready: ${pictures} pictures, ${Math.round(fs.statSync(path.join(work, 'picture-0.png')).size / 1024)} KB each`);

// ---- the app
const tools = process.env.WITNESS_TOOLS || path.join(os.homedir(), 'gormlin-witness-tools');
const { chromium } = createRequire(`${tools}/`)('playwright-core');
const xvfb = win ? { display: 'desktop', stop() {} } : await startXvfb();
const mock = await startMockModel({ logPath: path.join(out, 'mock-model.jsonl') });
const port = await freePort();
const app = await startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: out, extraArgs: ['--log-level=info'] });
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
let shots = 0;
const ctx = { page, log: new HostLog(dataRoot), mock, dataRoot, results: [], shot: async (label) => { await page.screenshot({ path: path.join(out, `${String(++shots).padStart(2, '0')}-remote-${label}.png`) }); } };

// ---- the debugger connection of this harness (the build of this scratch branch opens port 9333)
class CDP {
  static async open(url) {
    const c = new CDP(); c.id = 0; c.wait = new Map(); c.on = {};
    c.ws = new WebSocket(url);
    await new Promise((res, rej) => { c.ws.onopen = res; c.ws.onerror = (e) => rej(new Error(`debugger connection: ${e.message ?? e.type}`)); });
    c.ws.onmessage = (m) => { const o = JSON.parse(m.data); if (o.id) { const w = c.wait.get(o.id); c.wait.delete(o.id); o.error ? w.rej(new Error(JSON.stringify(o.error))) : w.res(o.result); } else c.on[o.method]?.(o.params); };
    return c;
  }
  call(method, params = {}) { return new Promise((res, rej) => { const id = ++this.id; this.wait.set(id, { res, rej }); this.ws.send(JSON.stringify({ id, method, params })); }); }
  close() { this.ws.close(); }
}
const json = async (p) => (await fetch(`http://127.0.0.1:9333${p}`)).json();
const shellTarget = async () => { const list = await json('/json/list'); const t = list.find((x) => x.type === 'page' && x.url.startsWith('gormlin://shell')); if (!t) throw new Error(`no shell page in ${JSON.stringify(list.map((x) => [x.type, x.url]))}`); return t; };
const onShell = async (fn) => { const c = await CDP.open((await shellTarget()).webSocketDebuggerUrl); try { return await fn(c); } finally { c.close(); } };
const evaluate = (c, expression) => c.call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true }).then((r) => { if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + ' ' + r.exceptionDetails.exception?.description); return r.result.value; });
const shellShot = (label) => onShell(async (c) => { const r = await c.call('Page.captureScreenshot', { format: 'png' }); fs.writeFileSync(path.join(out, `${String(++shots).padStart(2, '0')}-shell-${label}.png`), Buffer.from(r.data, 'base64')); }).catch((e) => console.log(`no picture ${label}: ${e.message}`));
const press = (name) => onShell((c) => evaluate(c, `(() => { const n = ${JSON.stringify(name)}; const all = [...document.querySelectorAll('[role=tab],button')]; const b = all.find((x) => (x.getAttribute('aria-label') || x.textContent || '').trim() === n) || all.find((x) => (x.textContent || '').trim().startsWith(n)); if (b) b.click(); return Boolean(b); })()`));

// ---- processes
const shellPid = () => { const r = ctx.log.all().filter((x) => x.msg === 'cef.read.context_lifecycle' && x.browser_id === 1); return r.length ? Number(String(r[r.length - 1].renderer_id).split(':')[0]) : 0; };
let shell = 0, gpu = 0;
function processMemory(pid) {
  if (!pid) return { ws: 0, priv: 0 };
  try {
    if (win) {
      const [ws, priv] = execFileSync('pwsh', ['-NoProfile', '-Command', `$p = Get-Process -Id ${pid}; "$($p.WorkingSet64) $($p.PrivateMemorySize64)"`]).toString().trim().split(' ').map(Number);
      return { ws: ws / 1048576, priv: priv / 1048576 };
    }
    const s = execFileSync('sudo', ['-n', 'cat', `/proc/${pid}/smaps_rollup`]).toString();
    const kb = (k) => Number(new RegExp(`^${k}:\\s+(\\d+)`, 'm').exec(s)?.[1] ?? 0) / 1024;
    return { ws: kb('Rss'), priv: kb('Private_Dirty') + kb('Private_Clean') + kb('Swap') };
  } catch (e) { return { ws: -1, priv: -1, error: e.message.slice(0, 120) }; }
}
// On Linux the app names its page processes by the number they have inside their sandbox: the one that grows when the page asks for memory is it.
const descendants = () => {
  const kids = (p) => { try { return fs.readdirSync(`/proc/${p}/task`).flatMap((t) => fs.readFileSync(`/proc/${p}/task/${t}/children`, 'utf8').trim().split(' ').filter(Boolean).map(Number)); } catch { return []; } };
  const found = []; const visit = (p) => { for (const k of kids(p)) { found.push(k); visit(k); } }; visit(app.child.pid); return found;
};
async function findShell() {
  const all = descendants;
  const before = new Map(all().map((p) => [p, processMemory(p).priv]));
  const grown = await onShell(async (c) => { await evaluate(c, `(() => { window.witnessHeld = new Uint8Array(160 << 20).fill(3); return 1; })()`); const now = all().map((p) => [p, processMemory(p).priv - (before.get(p) ?? 0)]).sort((a, b) => b[1] - a[1]); await evaluate(c, 'delete window.witnessHeld'); return now; });
  console.log(`page processes and what they grew: ${JSON.stringify(grown.slice(0, 3))}`);
  return grown[0][0];
}
function findGpu() {
  try {
    if (win) return Number(execFileSync('pwsh', ['-NoProfile', '-Command', `(Get-CimInstance Win32_Process -Filter "ParentProcessId = ${app.child.pid}" | Where-Object { $_.CommandLine -match '--type=gpu-process' } | Select-Object -First 1).ProcessId`]).toString().trim());
    return descendants().find((p) => fs.readFileSync(`/proc/${p}/cmdline`, 'utf8').includes('type=gpu-process')) ?? 0;
  } catch { return 0; }
}

// ---- one reading
const rows = [];
let began = Date.now();
async function read(label, turn) {
  const js = await onShell(async (c) => {
    await c.call('Performance.enable');
    const m = Object.fromEntries((await c.call('Performance.getMetrics')).metrics.map((x) => [x.name, x.value]));
    const d = await c.call('Memory.getDOMCounters');
    const heap = await c.call('Runtime.getHeapUsage').catch(() => ({}));
    const seen = await evaluate(c, `({ rows: document.querySelectorAll('[data-transcript-row-id]').length, elements: document.querySelectorAll('*').length, images: document.images.length, height: document.querySelector('.transcriptViewport__scroller')?.scrollHeight ?? 0 })`);
    return { used: heap.usedSize / 1048576, total: heap.totalSize / 1048576, embedder: (heap.embedderHeapUsedSize ?? 0) / 1048576, backing: (heap.backingStorageSize ?? 0) / 1048576, nodes: d.nodes, listeners: d.jsEventListeners, documents: d.documents, layout: m.LayoutObjects, task_s: m.TaskDuration, script_s: m.ScriptDuration, ...seen };
  });
  const p = processMemory(shell), g = processMemory(gpu), h = processMemory(app.child.pid);
  const jobs = ctx.log.jobLists?.() ?? 0;
  const row = { label, turn, minutes: (Date.now() - began) / 60000, renderer_ws: p.ws, renderer_private: p.priv, gpu_ws: g.ws, gpu_private: g.priv, main_ws: h.ws, main_private: h.priv, ...js, jobs };
  rows.push(row);
  fs.writeFileSync(path.join(out, 'readings.json'), JSON.stringify(rows, null, 1));
  const f = (v) => Math.round(v);
  console.log(`read ${label.padEnd(14)} turn ${String(turn).padStart(4)} ${row.minutes.toFixed(1).padStart(6)} min | page process ${f(p.ws)} ws ${f(p.priv)} private | gpu ${f(g.ws)}/${f(g.priv)} | js ${f(js.used)}/${f(js.total)} blink ${f(js.embedder)} buffers ${f(js.backing)} | nodes ${js.nodes} listeners ${js.listeners} layout ${js.layout} docs ${js.documents} | rows ${js.rows} elements ${js.elements} img ${js.images} height ${js.height} | cpu ${f(js.task_s)} s | main ${f(h.ws)}/${f(h.priv)}${p.error ? ` ${p.error}` : ''}`);
  return row;
}
// On Linux: which kinds of memory the page process owns.
function regions(label) {
  if (win) return;
  const sums = {}; let name = '';
  for (const l of execFileSync('sudo', ['-n', 'cat', `/proc/${shell}/smaps`], { maxBuffer: 1 << 28 }).toString().split('\n')) {
    const head = /^[0-9a-f]+-[0-9a-f]+ (\S+) \S+ \S+ \d+\s*(.*)$/.exec(l);
    if (head) name = (head[2] || 'anonymous').replace(/[0-9a-f]{16,}|\d{3,}/g, '#').replace(/^.*\//, '') + ' ' + head[1];
    const own = /^Private_(Dirty|Clean):\s+(\d+)/.exec(l); if (own) sums[name] = (sums[name] ?? 0) + Number(own[2]) / 1024;
  }
  console.log(`regions ${label}: ${Object.entries(sums).sort((a, b) => b[1] - a[1]).slice(0, 14).map(([k, v]) => `${k} ${Math.round(v)}`).join(', ')}`);
}
async function collect() { await onShell(async (c) => { await c.call('HeapProfiler.collectGarbage'); await c.call('HeapProfiler.collectGarbage'); }); }
async function snapshot(label) {
  const file = path.join(out, `${label}.heapsnapshot`);
  const w = fs.createWriteStream(file);
  await onShell(async (c) => { c.on['HeapProfiler.addHeapSnapshotChunk'] = (p) => w.write(p.chunk); await c.call('HeapProfiler.takeHeapSnapshot', { reportProgress: false, captureNumericValue: false }); });
  await new Promise((r) => w.end(r));
  console.log(`snapshot ${label}: ${Math.round(fs.statSync(file).size / 1048576)} MB`);
  try { analyse(file, path.join(out, `${label}.txt`)); } catch (e) { console.log(`analysis ${label} failed: ${e.stack}`); }
  await new Promise((r) => fs.createReadStream(file).pipe(zlib.createGzip({ level: 1 })).pipe(fs.createWriteStream(`${file}.gz`)).on('finish', r));
  fs.rmSync(file);
}
// What the private memory is made of, by the engine's own accounts.
async function account(label) {
  const c = await CDP.open((await json('/json/version')).webSocketDebuggerUrl);
  try {
    const events = [];
    c.on['Tracing.dataCollected'] = (p) => events.push(...p.value.filter((e) => e.ph === 'v' || e.ph === 'V' || (e.ph === 'M' && e.name === 'process_name')));
    const done = new Promise((r) => { c.on['Tracing.tracingComplete'] = r; });
    await c.call('Tracing.start', { transferMode: 'ReportEvents', traceConfig: { recordMode: 'recordAsMuchAsPossible', includedCategories: ['disabled-by-default-memory-infra'], excludedCategories: ['*'], memoryDumpConfig: { triggers: [] } } });
    await c.call('Tracing.requestMemoryDump', { deterministic: false, levelOfDetail: 'detailed' });
    await c.call('Tracing.end');
    await done;
    fs.writeFileSync(path.join(out, `account-${label}.json.gz`), zlib.gzipSync(JSON.stringify(events)));
    const sums = {};
    for (const e of events) if (e.ph === 'v' && (e.pid === shell || e.pid === gpu)) for (const [name, a] of Object.entries(e.args?.dumps?.allocators ?? {})) {
      const depth = name.split('/').length; if (depth > 2 || name.startsWith('global')) continue;
      const size = parseInt(a.attrs?.size?.value ?? '0', 16) / 1048576; if (size < 3) continue;
      sums[e.pid === shell ? 'page' : 'gpu'] = [...(sums[e.pid === shell ? 'page' : 'gpu'] ?? []), [name, Math.round(size)]];
    }
    for (const [who, list] of Object.entries(sums)) console.log(`account ${label} ${who}: ${list.sort((a, b) => b[1] - a[1]).slice(0, 28).map(([n, v]) => `${n} ${v}`).join(', ')}`);
    if (!Object.keys(sums).length) console.log(`account ${label}: nothing (events ${events.length}, pids ${[...new Set(events.map((e) => e.pid))]})`);
  } catch (e) { console.log(`account ${label} failed: ${e.message}`); } finally { c.close(); }
}

// Every drawn frame of the shell's chat: how far the row under the reader's eye moved since the frame before.
const RECORDER = `(() => {
  const seen = window.witnessSeen = { phase: 'running', frames: [] }; let last = null, wheel = 0;
  addEventListener('wheel', (e) => { wheel += e.deltaY; }, { passive: true, capture: true });
  const channel = new MessageChannel();
  channel.port1.onmessage = () => {
    const s = document.querySelector('.transcriptViewport__scroller'); if (!s) return;
    const box = s.getBoundingClientRect(); const rows = [...s.querySelectorAll('[data-transcript-window-row-id]')];
    const again = last && rows.find((r) => r.dataset.transcriptWindowRowId === last.id);
    const moved = again ? Math.round((again.getBoundingClientRect().top - last.top) * 10) / 10 : null;
    const eye = box.top + box.height / 3; const row = rows.find((r) => { const q = r.getBoundingClientRect(); return q.top <= eye && q.bottom + 18 > eye; });
    const gone = last && !again; const before = last?.id;
    last = row ? { id: row.dataset.transcriptWindowRowId, top: row.getBoundingClientRect().top } : null;
    seen.frames.push([seen.phase, Math.round(performance.now()), moved, Math.round(s.scrollTop), s.scrollHeight, Math.round(s.scrollHeight - s.scrollTop - s.clientHeight), last?.id ?? '', wheel, gone ? before : '']); wheel = 0;
  };
  const frame = () => { channel.port2.postMessage(0); requestAnimationFrame(frame); }; requestAnimationFrame(frame);
})()`;
async function look(turn) {
  const phase = (name) => onShell((c) => evaluate(c, `window.witnessSeen.phase = ${JSON.stringify(name)}`));
  const at = (c) => evaluate(c, `(() => { const s = document.querySelector('.transcriptViewport__scroller'); return { top: Math.round(s.scrollTop), end: Math.round(s.scrollHeight - s.scrollTop - s.clientHeight), height: s.scrollHeight }; })()`);
  const wheel = (dy, stop, most) => onShell(async (c) => {
    const box = await evaluate(c, `(() => { const r = document.querySelector('.transcriptViewport__scroller').getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    let still = 0;
    for (let i = 0; i < most && still < 40; i++) { const b = await at(c); if (stop(b)) still++; else still = 0; await c.call('Input.dispatchMouseEvent', { type: 'mouseWheel', x: box.x, y: box.y, deltaX: 0, deltaY: dy }); await sleep(30); }
    return at(c);
  });
  const texts = (c) => evaluate(c, `(() => { const box = document.querySelector('.transcriptViewport__scroller').getBoundingClientRect(); return [...document.querySelectorAll('.transcriptViewport__scroller h2, .transcriptViewport__scroller [data-role=user]')].filter((x) => { const r = x.getBoundingClientRect(); return r.bottom > box.top && r.top < box.bottom; }).map((x) => x.textContent.replace(/\\s+/g, ' ').slice(0, 60)); })()`);
  await onShell((c) => evaluate(c, RECORDER));
  for (let n = 1; n <= TURNS; n++) await turn(n % 14 === 0 ? 'witness compact WITNESS_COMPACT' : `day ${n} WITNESS_DAY ${n}`);
  await shellShot('all-turns'); console.log(`after ${TURNS} turns ${JSON.stringify(await onShell(at))}`); await read('after the turns', TURNS);
  await phase('up'); console.log(`scrolled up to ${JSON.stringify(await wheel(-600, (b) => b.top < 2, 4000))}, there: ${JSON.stringify(await onShell(texts))}`); await shellShot('at-the-start'); await read('at the start', TURNS);
  await phase('stay up'); for (let n = TURNS + 1; n <= TURNS + 3; n++) await turn(`day ${n} WITNESS_DAY ${n}`); console.log(`three turns later, still up: ${JSON.stringify(await onShell(at))}, there: ${JSON.stringify(await onShell(texts))}`);
  await phase('down'); console.log(`down to ${JSON.stringify(await wheel(600, (b) => b.end < 2, 4000))}`); await sleep(1000);
  await phase('after'); for (let n = TURNS + 4; n <= TURNS + 6; n++) await turn(`day ${n} WITNESS_DAY ${n}`); console.log(`three more turns at the end: ${JSON.stringify(await onShell(at))}, there: ${JSON.stringify(await onShell(texts))}`); await shellShot('at-the-end'); await read('at the end again', TURNS + 6);
  await wheel(-300, () => false, 12); await phase('a little up'); await sleep(500); for (let n = TURNS + 7; n <= TURNS + 9; n++) await turn(`day ${n} WITNESS_DAY ${n}`); await shellShot('a-little-up'); console.log(`a little up: ${JSON.stringify(await onShell(at))}`);
  const frames = await onShell((c) => evaluate(c, 'window.witnessSeen.frames')); fs.writeFileSync(path.join(out, 'frames.json'), JSON.stringify(frames));
  for (const name of [...new Set(frames.map((f) => f[0]))]) {
    const own = frames.filter((f) => f[0] === name), v = own.map((f) => f[2]).filter((x) => x !== null);
    console.log(`frames ${name}: ${own.length}; the row under the eye moved from ${v.reduce((a, x) => Math.min(a, x), 0)} to ${v.reduce((a, x) => Math.max(a, x), 0)} px; it was gone in ${own.filter((f) => f[8]).length}; against the wheel ${own.filter((f) => name === 'up' && f[2] < -1 || name === 'down' && f[2] > 1).length}; largest distance from the end ${own.reduce((a, f) => Math.max(a, f[5]), 0)}`);
  }
  frames.forEach((f, i) => { const p = frames[i - 1]; if (p && f[4] < p[4] - 3000) console.log(`frames letting go: at ${f[1]} ms (${f[0]}) height ${p[4]} -> ${f[4]}, from the end ${p[5]} -> ${f[5]}, the row under the eye moved ${f[2]} px${f[8] ? ' (gone)' : ''}, next frame ${frames[i + 1]?.[2]} px`); });
}

let code = 0;
try {
  await page.goto(`http://127.0.0.1:${port}/`);
  await composer(page).or(setupShown(page)).first().waitFor();
  await sleep(3000);
  if (await setupShown(page).isVisible()) await setupWalk(ctx);
  await connectModel(page, mock.port, 'openrouter', 'witness-pictures-not-a-secret');
  await page.getByRole('button', { name: /^Selected model for next message/ }).click();
  await page.locator('.gormlinComposer__modelChoice').filter({ hasText: 'witness-model', hasNotText: 'Image input not reported' }).first().click();
  await fullTier(page).catch((e) => console.log(`full tier: ${e.message.split('\n')[0]}`));
  let main = '';
  const turn = async (prompt, ms = 180000) => {
    const mark = ctx.log.mark();
    await sendPrompt(ctx, prompt);
    const end = Date.now() + ms;
    for (;;) {
      const seen = ctx.log.after(mark), sent = sentTo(seen);
      if (sent && seen.some(committedTurnOf(sent))) { main = sent.conversationId; return true; }
      if (Date.now() > end) { console.log(`turn not ended in ${ms / 1000} s: ${prompt}`); await ctx.shot('stuck'); return false; }
      await sleep(100);
    }
  };
  await turn('witness first message');
  // The app's own window starts now, on the same chat.
  // As wide as a person's: chat and Board side by side. It lasts as long as this connection.
  const wide = await CDP.open((await shellTarget()).webSocketDebuggerUrl);
  if (!process.env.SHELL_DAY_NARROW) await wide.call('Emulation.setDeviceMetricsOverride', { width: 2000, height: 1150, deviceScaleFactor: 1, mobile: false });
  await onShell(async (c) => {
    c.on['Runtime.exceptionThrown'] = (p) => console.log(`page exception: ${p.exceptionDetails.text} ${p.exceptionDetails.exception?.description?.slice(0, 600)}`);
    c.on['Runtime.consoleAPICalled'] = (p) => { if (p.type === 'error' || p.type === 'warning') console.log(`page ${p.type}: ${p.args.map((x) => x.value ?? x.description).join(' ').slice(0, 500)}`); };
    c.on['Log.entryAdded'] = (p) => console.log(`page log: ${p.entry.level} ${p.entry.text} ${p.entry.url ?? ''}`.slice(0, 500));
    await c.call('Runtime.enable'); await c.call('Log.enable');
    await c.call('Page.reload');
    for (let i = 0; i < 60; i++) { await sleep(500); if (await evaluate(c, `document.querySelectorAll('[role=tab]').length`).catch(() => 0)) break; }
    console.log(`shell shows ${await evaluate(c, `document.querySelectorAll('*').length + ' elements, tabs: ' + [...document.querySelectorAll('[role=tab]')].map((x) => x.textContent.trim()).join('|') + ' at ' + innerWidth + 'x' + innerHeight + ' ' + location.href`)}`);
  });
  await sleep(4000);
  shell = win ? shellPid() : await findShell(); gpu = findGpu();
  console.log(`shell page process ${shell}, gpu ${gpu}, app ${app.child.pid}, chat ${main}`);
  console.log(`Board pressed: ${await press('Board')}`);
  await sleep(3000);
  await shellShot('start');
  began = Date.now();
  await read('start', 0);
  if (!process.env.SHELL_DAY_LOOK) {
  await account('start'); regions('start');
  await collect();
  await read('start, live', 0);
  await snapshot('start');
  }
  if (process.env.SHELL_DAY_LOOK) await look(turn); else {
  let n = 0, lastRead = Date.now(), missed = 0;
  for (n = 1; n <= TURNS && Date.now() - began < MINUTES * 60000 && missed < 5; n++) {
    if (!await turn(n % 14 === 0 ? 'witness compact WITNESS_COMPACT' : n % 9 === 0 ? `child ${n} WITNESS_CHILD` : n % 11 === 0 ? `run ${n} WITNESS_DAG 1` : `day ${n} WITNESS_DAY ${n}`)) missed++;
    if (n % 20 === 0 || Date.now() - lastRead > 240000) { await read('running', n); lastRead = Date.now(); }
    if (n === 30) await shellShot('turn-30');
    if (n === Math.floor(TURNS * 0.3)) { console.log(`Jobs pressed: ${await press('Jobs')}`); await sleep(1500); await shellShot('jobs'); }
    if (n === Math.floor(TURNS * 0.35)) { console.log(`Artifacts pressed: ${await press('Artifacts')}`); await sleep(1500); await shellShot('artifacts'); }
    if (n === Math.floor(TURNS * 0.4)) { console.log(`Admin pressed: ${await press('Admin')}`); await sleep(1500); await shellShot('admin'); }
    if (n === Math.floor(TURNS * 0.45)) { console.log(`Chat pressed: ${await press('Chat')}`); await press('Board'); await sleep(1500); await shellShot('chat-again'); }
  }
  await shellShot('end');
  await read('end', n - 1);
  await account('end'); regions('end');
  await sleep(90000);
  await read('settled', n - 1);
  await collect();
  await sleep(3000);
  await read('live', n - 1);
  await account('live'); regions('live');
  await snapshot('end');
  // Reading back: up through the saved history, then down again.
  await onShell(async (c) => {
    const box = await evaluate(c, `(() => { const r = document.querySelector('.transcriptViewport__scroller').getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    const wheel = async (dy) => c.call('Input.dispatchMouseEvent', { type: 'mouseWheel', x: box.x, y: box.y, deltaX: 0, deltaY: dy });
    let still = 0;
    for (let i = 0; i < 2500 && still < 40; i++) { const b = await evaluate(c, `(() => { const s = document.querySelector('.transcriptViewport__scroller'); return [s.scrollTop, s.scrollHeight]; })()`); await wheel(-900); await sleep(25); still = b[0] < 2 ? still + 1 : 0; }
  });
  await shellShot('scrolled-up');
  await read('scrolled up', n - 1);
  await onShell(async (c) => {
    await evaluate(c, `(() => { const s = document.querySelector('.transcriptViewport__scroller'); s.scrollTop = s.scrollHeight; })()`);
  });
  await sleep(3000);
  await shellShot('down-again');
  for (let k = 1; k <= 10; k++) await turn(`day ${n + k} WITNESS_DAY ${n + k}`);
  await read('down again', n + 9);
  await sleep(30000);
  await collect();
  await read('down, live', n + 9);
  const counts = {};
  for (const f of [...ctx.log.segments().map((s) => ctx.log.unpack(s).toString('utf8')), fs.readFileSync(ctx.log.file, 'utf8')]) for (const l of f.split('\n')) { const m = /"msg":"([^"]+)"/.exec(l)?.[1]; if (m) counts[m] = (counts[m] ?? 0) + 1; }
  console.log(`host log: ${Object.entries(counts).sort((a, b) => b[1] - a[1]).slice(0, 30).map(([k, v]) => `${k} ${v}`).join('; ')}`);
  }
} catch (e) { code = 1; console.log(`FAILED ${e.stack}`); await ctx.shot('failed').catch(() => {}); await shellShot('failed'); } finally {
  await browser.close(); await app.stop(); xvfb.stop(); mock.server.close();
  try { fs.copyFileSync(path.join(dataRoot, 'logs', 'gormlin.log.jsonl'), path.join(out, 'gormlin.log.jsonl')); } catch { /* none */ }
}
process.exit(code);
