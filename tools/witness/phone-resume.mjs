// phone-resume: a phone whose socket drops reconnects without reloading, resumes the open chat from its cursor
// (no second transcript read) and the host keeps streaming that chat's frames to it.
import fs from 'node:fs';
import { sleep } from './lib.mjs';
import { sendPrompt } from './scenarios.mjs';

export async function phoneResume(ctx) {
  const { page: first, log } = ctx;
  const phone = await (await first.context().browser().newContext()).newPage();
  const consoleLog = ctx.mockLog.replace(/[^/]*$/, 'phone-resume-console.log');
  phone.on('console', (m) => fs.appendFileSync(consoleLog, `${new Date().toISOString()} ${m.type()} ${m.text()}\n`));
  await phone.setViewportSize({ width: 390, height: 844 });
  const sockets = [];
  await phone.routeWebSocket(/\/lan\/ws/, (ws) => { ws.connectToServer(); sockets.push(ws); });
  const tGoto = Date.now();
  await phone.goto(first.url());
  await phone.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  // The first attach has to be finished (and painted) before the link drops: only then is there a cursor to resume from.
  const firstAttach = await untilLine(log, tGoto, (r) => r.msg === 'viewer.resume', 30000);
  if (!firstAttach) throw new Error('phone-resume: the phone never finished its first attach');
  await sleep(1500);
  const t0 = Date.now();
  sockets.at(-1).close({ code: 1013, reason: 'witness: link dropped' }); // the page's own socket goes away: the phone leaves Wi-Fi range
  const reconnected = await untilLine(log, t0, (r) => r.msg === 'remote viewer connected', 30000);
  await sleep(2500);
  const mine = (r) => [r.endpoint, r.endpoint_id, r['ui.endpoint_id']].includes(reconnected?.endpoint); // other viewers (the main page) log too
  const resume = log.since(t0).find((r) => r.msg === 'viewer.resume' && r['ui.decision'] === 'resumed');
  const watch = log.since(t0).find((r) => r.msg === 'viewer frames watch registered' && mine(r));
  await sendPrompt({ page: phone }, 'witness phoneresume WITNESS_SLOW 8');
  const t1 = Date.now();
  await sleep(6000);
  // The slow reply must be saved before the next scenario starts a turn of its own (a chat runs one turn at a time).
  await untilLine(log, t1, (r) => r.msg === 'message: committed', 30000);
  const posted = log.since(t1).filter((r) => r.msg === 'viewer frames posted' && mine(r) && r.attachment_id === watch?.attachment_id);
  const hydrates = log.since(t0).filter((r) => r.msg === 'conversation attach served' && r.attachment_id === watch?.attachment_id);
  await ctx.shot('phone-resume-after').catch(() => {});
  await phone.screenshot({ path: `${ctx.mockLog.replace(/[^/]*$/, '')}phone-resume.png` });
  const extra = {
    reconnected: reconnected ? `remote viewer connected ${Date.parse(reconnected.time) - t0} ms after the drop` : 'NO reconnect within 30 s',
    resume_event: resume ? JSON.stringify(Object.fromEntries(Object.entries(resume).filter(([k]) => k.startsWith('ui.')))) : 'NONE',
    transcript_reads_after_drop: hydrates.length,
    watch_registered: watch ? `${watch.cause} attachment=${watch.attachment_id} after=${watch.after_sequence}` : 'NONE',
    frames_pushed_while_streaming: posted.length,
  };
  ctx.results.push({ name: 'phone-resume', ...extra });
  console.log('\n--- phone-resume ---');
  for (const [k, v] of Object.entries(extra)) console.log(`phone-resume: ${k}=${v}`);
  await phone.close();
  if (!reconnected || !resume || !watch || posted.length === 0) throw new Error('phone-resume: reconnect, resume, watch or streaming missing; see lines above');
}

async function untilLine(log, t0, match, ms) {
  const end = Date.now() + ms;
  while (Date.now() < end) { const hit = log.since(t0).find(match); if (hit) return hit; await sleep(200); }
  return null;
}
