// Process and log helpers for tools/witness/ui-controls.mjs (Linux/WSL only).
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import net from 'node:net';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export { sleep };

// An OS-chosen free loopback port. WSL here runs mirrored networking, so 127.0.0.1 is shared
// with Windows: a fixed port could collide with (or be seen by) the operator's own programs.
export function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.once('error', reject);
    srv.listen(0, '127.0.0.1', () => { const { port } = srv.address(); srv.close(() => resolve(port)); });
  });
}

// Xvfb on the first free display from :90. WSLg mounts /tmp/.X11-unix read-only,
// so `-displayfd` probing fails there; an explicit display number still serves
// clients over the abstract socket (Xvfb prints socket warnings and carries on).
export async function startXvfb() {
  for (let n = 90; n < 110; n++) {
    const child = spawn('Xvfb', [`:${n}`, '-screen', '0', '1440x900x24', '-nolisten', 'tcp'], { stdio: ['ignore', 'ignore', 'ignore'] });
    let died = false;
    child.once('exit', () => { died = true; });
    await sleep(1500);
    if (!died) return { display: `:${n}`, stop: () => child.kill('SIGTERM') };
  }
  throw new Error('no free Xvfb display between :90 and :109');
}

// The jsonl diagnostic log of a data root, read fresh on every call.
export class HostLog {
  constructor(dataRoot) { this.file = path.join(dataRoot, 'logs', 'gormlin.log.jsonl'); }
  all() {
    if (!fs.existsSync(this.file)) return [];
    const out = [];
    for (const line of fs.readFileSync(this.file, 'utf8').split('\n')) {
      if (!line) continue;
      try { out.push(JSON.parse(line)); } catch { /* a half-written tail line */ }
    }
    return out;
  }
  // The log's time field carries the local UTC offset, so compare instants, not strings.
  since(ms) { return this.all().filter((r) => Date.parse(r.time) >= ms); }
  async waitFor(pred, timeoutMs, what) {
    const end = Date.now() + timeoutMs;
    while (Date.now() < end) {
      const hit = this.all().find(pred);
      if (hit) return hit;
      await sleep(250);
    }
    throw new Error(`timed out after ${timeoutMs}ms waiting for host log: ${what}`);
  }
}

// Start the Linux build on a display with its own data root and remote view.
export async function startApp({ pkg, dataRoot, port, display, outDir, extraArgs = [] }) {
  fs.mkdirSync(dataRoot, { recursive: true });
  const args = ['--data-root', dataRoot, '--remote-listen', `127.0.0.1:${port}`, '--exit-after-seconds', '3600', ...extraArgs];
  const stderr = fs.openSync(path.join(outDir, 'gormlin-stderr.log'), 'a');
  const child = spawn(path.join(pkg, 'gormlin'), args, { cwd: pkg, env: { ...process.env, DISPLAY: display }, stdio: ['ignore', stderr, stderr] });
  let exited = null;
  child.once('exit', (code, sig) => { exited = { code, sig }; });
  const log = new HostLog(dataRoot);
  await log.waitFor((r) => r.msg === 'window receipt' && r.stage === 'host-ready', 90000, 'host-ready');
  await log.waitFor((r) => r.msg === 'remote listener serving', 30000, 'remote listener serving');
  return {
    log, child, args, exited: () => exited,
    async stop() {
      if (exited) return;
      child.kill('SIGTERM');
      for (let i = 0; i < 40 && !exited; i++) await sleep(250);
      if (!exited) child.kill('SIGKILL');
    },
  };
}

// Timing fields a control route logs; the witness prints whichever are present.
const TIMING_KEYS = ['queue_ms', 'waited_ms', 'kill_ms', 'serve_ms', 'save_ms', 'elapsed_ms', 'request_ms', 'disposition', 'outcome', 'cause'];
const ID_KEYS = ['operation_id', 'target_operation_id', 'job_id', 'run_id', 'task_id', 'goal_id', 'conversation_id', 'command_id', 'intent', 'action', 'lane'];

// Records since `iso` that look like a control route (or any record carrying a
// control-style timing), as one printable line each.
export function controlLines(records, patterns) {
  const re = patterns instanceof RegExp ? patterns : /stop|cancel|interrupt|control|background|pause|resume|send.?now|abandon/i;
  const lines = [];
  for (const r of records) {
    const hasTiming = ['queue_ms', 'kill_ms', 'request_ms', 'waited_ms'].some((k) => k in r);
    if (r.module === 'ui.events' && /\.shown$/.test(r.msg || '')) continue; // display chatter, not a control
    if (!(re.test(r.msg || '') || hasTiming)) continue;
    const parts = [`${r.time.slice(11, 23)} ${r.level} ${JSON.stringify(r.msg)} module=${r.module || ''}`];
    for (const k of [...ID_KEYS, ...TIMING_KEYS]) if (k in r) parts.push(`${k}=${JSON.stringify(r[k])}`);
    lines.push(parts.join(' '));
  }
  return lines;
}

// Open the Goals panel. The Goals button toggles, and a scenario that ran before
// may have left the panel open, so press it only when the panel is not showing.
export const openGoals = async (page) => {
  const newGoal = page.getByRole('button', { name: 'New goal' });
  if (await newGoal.isVisible()) return;
  await page.getByRole('button', { name: 'Goals', exact: true }).first().click();
  await newGoal.waitFor({ state: 'visible', timeout: 10000 });
};
