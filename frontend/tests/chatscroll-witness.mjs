// Real-browser witness for switching between two long chats (bug gormlin_bugs:548).
// Builds tests/fixtures/chatscroll-fixture (real Transcript + TranscriptViewport, keyed by conversation
// like ChatSurface), serves it on an ephemeral port, drives a private headless Chrome/Edge over CDP with
// real wheel input, and prints each measured position as JSON. Screenshots go to <repo>/.tmp/chatscroll-witness.
//   cd frontend && node tests/chatscroll-witness.mjs [label]
import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { extname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const label = process.argv[2] ?? 'run';
const root = fileURLToPath(new URL('./fixtures/chatscroll-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/chatscroll-fixture/', import.meta.url));
const shots = fileURLToPath(new URL('../../.tmp/chatscroll-witness/', import.meta.url));
mkdirSync(shots, { recursive: true });
await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()], build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' };
const server = createServer((request, response) => {
  const path = join(outDir, decodeURIComponent(new URL(request.url, 'http://x').pathname).replace(/^\/$/, '/index.html'));
  if (!path.startsWith(outDir) || !existsSync(path)) { response.writeHead(404).end(); return; }
  response.writeHead(200, { 'content-type': types[extname(path)] ?? 'application/octet-stream' }).end(readFileSync(path));
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
const pageURL = `http://127.0.0.1:${server.address().port}/index.html`;

const browsers = ['C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'];
const profile = mkdtempSync(join(tmpdir(), 'gormlin-chatscroll-'));
const chrome = spawn(browsers.find(existsSync), ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`,
  '--window-size=1000,800', '--no-first-run', '--no-default-browser-check', '--disable-gpu', 'about:blank'], { stdio: 'ignore' });
let port = '';
for (let i = 0; i < 100 && !port; i += 1) {
  await new Promise((resolve) => setTimeout(resolve, 100));
  const file = join(profile, 'DevToolsActivePort');
  if (existsSync(file)) port = readFileSync(file, 'utf8').split('\n')[0].trim();
}
const target = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find((item) => item.type === 'page');
const socket = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((resolve) => socket.addEventListener('open', resolve, { once: true }));
let nextId = 0; const waiting = new Map(); const events = [];
socket.addEventListener('message', ({ data }) => {
  const message = JSON.parse(data);
  if (message.id !== undefined) { waiting.get(message.id)?.(message); waiting.delete(message.id); return; }
  if (message.method === 'Runtime.consoleAPICalled' && message.params.args[0]?.value === 'ui-event') events.push(JSON.parse(message.params.args[1].value));
});
const send = (method, params = {}) => new Promise((resolve, reject) => {
  const id = ++nextId;
  waiting.set(id, (message) => message.error ? reject(new Error(`${method}: ${message.error.message}`)) : resolve(message.result));
  socket.send(JSON.stringify({ id, method, params }));
});
const evaluate = async (expression) => (await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })).result.value;
const settle = () => evaluate('new Promise((r) => { let n = 0; const f = () => (++n >= 8 ? setTimeout(r, 300) : requestAnimationFrame(f)); requestAnimationFrame(f); })');
const frame = () => evaluate('new Promise((r) => requestAnimationFrame(() => r()))');
const position = () => evaluate('window.chatscroll.position()');
const wheel = async (deltaY, times) => {
  for (let i = 0; i < times; i += 1) { await send('Input.dispatchMouseEvent', { type: 'mouseWheel', x: 380, y: 400, deltaX: 0, deltaY }); await frame(); }
  await settle();
};
const shot = async (name) => {
  const { data } = await send('Page.captureScreenshot', { format: 'png' });
  writeFileSync(join(shots, `${label}-${name}.png`), Buffer.from(data, 'base64'));
};

const results = [];
const record = (step, value, expect) => { results.push({ step, ...value, expect }); console.log(JSON.stringify({ step, ...value, expect })); };
try {
  await send('Runtime.enable'); await send('Page.enable');
  await send('Page.navigate', { url: pageURL });
  await new Promise((resolve) => setTimeout(resolve, 1500)); await settle();
  record('assistant_first_open', await position(), 'latest');
  await wheel(-700, 6);
  const left = await position();
  record('assistant_left_scrolled_up', left, 'user choice');
  if (process.env.CHATSCROLL_ONLY === 'prepend') {
    await evaluate("document.querySelector('.transcriptViewport__history button').click()"); await settle();
    record('assistant_after_prepend_no_switch', await position(), `${left.anchor_id}@${left.anchor_offset}`);
    throw new Error('prepend-only run ends here');
  }
  await shot('1-assistant-left');
  await evaluate("window.chatscroll.switchTo('prime')"); await settle();
  record('prime_first_open', await position(), 'latest');
  await evaluate("window.chatscroll.switchTo('assistant')"); await settle();
  record('assistant_back', await position(), `${left.anchor_id}@${left.anchor_offset}`);
  await shot('2-assistant-back');
  await evaluate("window.chatscroll.stream('prime', true); window.chatscroll.stream('prime', true)"); await settle();
  await evaluate("window.chatscroll.switchTo('prime')"); await settle();
  record('prime_back_after_new_messages', await position(), 'latest');
  for (let i = 0; i < 5; i += 1) { await evaluate("window.chatscroll.stream('prime', false)"); await frame(); }
  await settle();
  record('prime_streaming_follow', await position(), 'latest');
  await evaluate("window.chatscroll.switchTo('assistant')"); await settle();
  await evaluate("window.chatscroll.stream('assistant', true)"); await settle();
  record('assistant_back_while_its_turn_streams', await position(), `${left.anchor_id}@${left.anchor_offset}`);
  for (let i = 0; i < 10; i += 1) {
    await evaluate("window.chatscroll.switchTo('prime')"); await frame();
    await evaluate("window.chatscroll.stream('prime', false); window.chatscroll.switchTo('assistant')"); await frame();
  }
  await settle();
  record('assistant_after_10_fast_switches', await position(), `${left.anchor_id}@${left.anchor_offset}`);
  await evaluate("window.chatscroll.switchTo('prime')"); await settle();
  record('prime_after_10_fast_switches', await position(), 'latest');
  await evaluate("window.chatscroll.switchTo('assistant')"); await settle();
  // The real path: the Load older messages button (older.load captures the anchor, then the page is prepended).
  await evaluate("document.querySelector('.transcriptViewport__history button').click()"); await settle();
  record('assistant_after_prepend', await position(), `${left.anchor_id}@${left.anchor_offset}`);
  await evaluate("window.chatscroll.switchTo('prime')"); await settle();
  await evaluate('window.setChatWidth(560)'); await settle();
  record('prime_after_resize', await position(), 'latest');
  await evaluate("window.chatscroll.switchTo('assistant')"); await settle();
  record('assistant_back_after_prepend_and_resize', await position(), `${left.anchor_id}@~`);
  await shot('3-assistant-final');
} finally {
  writeFileSync(join(shots, `${label}-positions.json`), JSON.stringify(results, null, 2));
  writeFileSync(join(shots, `${label}-ui-events.json`), JSON.stringify(events.filter((event) => event.event.startsWith('transcript.')), null, 2));
  socket.close(); server.close();
  const exited = new Promise((resolve) => chrome.once('exit', resolve));
  chrome.kill(); await exited;
  try { rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 }); }
  catch (error) { console.error(`profile left at ${profile}: ${error.code}`); }
}
