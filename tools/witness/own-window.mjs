// Scratch: the app's own window, started slowly on a data root that has a model, with a picture every half second.
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { startXvfb, freePort, sleep, mac, HostLog } from './lib.mjs';

const [pkg, dataRoot, out] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const x = await startXvfb();
const env = { ...process.env, DISPLAY: x.display };
const shot = (name) => { const f = path.join(out, `${name}.png`); try { mac ? execFileSync('/usr/sbin/screencapture', ['-x', f]) : execFileSync('import', ['-window', 'root', f], { env }); } catch (e) { console.log(`no picture ${name}: ${e.message}`); } };

async function start(name, on, off, pictures) {
  const log = new HostLog(dataRoot);
  const at = log.mark();
  const t0 = Date.now();
  const app = spawn(path.join(pkg, 'gormlin'), ['--data-root', dataRoot, '--remote-listen', `127.0.0.1:${await freePort()}`, '--exit-after-seconds', '3600', '--log-level=debug', ...(mac ? ['--browser-mock-keychain'] : [])],
    { cwd: pkg, env, stdio: 'ignore' });
  let slow = off > 0;
  const run = (async () => { while (slow) { process.kill(app.pid, 'SIGSTOP'); await sleep(off); process.kill(app.pid, 'SIGCONT'); await sleep(on); } })().catch((e) => console.log(e.message));
  for (let i = 0; i < pictures; i++) { await sleep(500); shot(`${name}-${String(Date.now() - t0).padStart(6, '0')}`); }
  slow = false; await run;
  for (const r of log.after(at)) if (/^(chat\.|composer\.|shell\.cef|window receipt|shell\.responsive)/.test(r.msg || '')) console.log(name, Date.parse(r.time) - t0, r.msg, r.stage || '', JSON.stringify(Object.fromEntries(Object.entries(r).filter(([k]) => k.startsWith('ui.')))).slice(0, 300));
  app.kill('SIGTERM'); await sleep(6000); app.kill('SIGKILL');
}
await start('normal', 0, 0, 16);
await start('slow', 40, 360, 60);
x.stop();
process.exit(0);
