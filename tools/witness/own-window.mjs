// Scratch: the app's own window, started slowly on a data root that has a model; a person's mouse and keyboard on it.
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { startXvfb, freePort, sleep, mac, HostLog } from './lib.mjs';
import { startMockModel } from './mock-model.mjs';

const [pkg, dataRoot, out, person] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const seen = execFileSync('grep', ['-rhoaE', '127\\.0\\.0\\.1:[0-9]+/v1', dataRoot, '--include=*.json*', '--include=*.toon', '--exclude-dir=logs'], { encoding: 'utf8' }).split('\n')[0];
const port = Number(/:(\d+)\//.exec(seen)[1]);
const mock = await startMockModel({ logPath: path.join(out, 'mock.jsonl'), port });
console.log(`model at ${seen}, mock on ${mock.port}`);
const x = await startXvfb();
const env = { ...process.env, DISPLAY: x.display };
const t0 = Date.now();
const shot = (name) => { const f = path.join(out, `${name}.png`); mac ? execFileSync('/usr/sbin/screencapture', ['-x', f]) : execFileSync('import', ['-window', 'root', f], { env }); console.log(Date.now() - t0, 'picture', name); };
const act = (what, ...args) => { console.log(Date.now() - t0, what, ...args); mac ? execFileSync(person, [what, ...args.map(String)]) : execFileSync('xdotool', { click: ['mousemove', ...args, 'click', '1'], type: ['type', '--delay', '30', ...args], left: ['key', '--repeat', ...args, 'Left'], return: ['key', 'Return'] }[what].map(String), { env }); };
const log = new HostLog(dataRoot), at = log.mark();
const has = (msg, n = 1) => log.after(at).filter((r) => r.msg === msg).length >= n;
const until = async (what, fn) => { for (let i = 0; i < 1800; i++) { if (fn()) return; await sleep(50); } shot(`never-${what}`); throw new Error(`never: ${what}`); };
const app = spawn(path.join(pkg, 'gormlin'), ['--data-root', dataRoot, '--remote-listen', `127.0.0.1:${await freePort()}`, '--exit-after-seconds', '3600', '--log-level=debug', ...(mac ? ['--browser-mock-keychain'] : [])], { cwd: pkg, env, stdio: 'ignore' });
let slower; // a process of its own: this one waits for its commands
const fast = async () => { slower?.kill('SIGKILL'); await sleep(100); app.kill('SIGCONT'); };
let failed = 0;
try {
  await until('host', () => has('window receipt', 5));
  // The host runs 20 ms of every 600 from here until the chat is there.
  slower = spawn('sh', ['-c', `while kill -STOP ${app.pid}; do sleep 0.58; kill -CONT ${app.pid}; sleep 0.02; done`], { stdio: 'ignore' });
  await until('box', () => has('composer.editor.ready', 2));
  act('click', ...(mac ? [400, 628] : [500, 753]));
  act('type', 'typed while it as opening');
  act('left', 10);
  for (let i = 1; i < 90 && !has('chat.restore.rest_done'); i++) { shot(`1-opening-${String(i).padStart(2, '0')}`); await sleep(700); }
  await fast();
  await sleep(5000);
  shot('2-chat-known');
  act('type', 'w'); await sleep(1000);
  shot('3-typed-on');
  act('return'); await sleep(8000);
  shot('4-sent');
} catch (e) { failed = 1; console.log(e.message); }
await fast();
for (const r of log.after(at)) if (/^(chat\.restore|composer\.(editor|focus|key)|window receipt|conversation send|shell\.responsive)/.test(r.msg || '')) console.log('log', Date.parse(r.time) - t0, r.msg, r.stage || '', r['ui.ms'] || '', r['ui.mode'] || '');
app.kill('SIGTERM'); await sleep(6000); app.kill('SIGKILL');
x.stop();
process.exit(failed);

