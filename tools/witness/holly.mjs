import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { once } from 'node:events';
import { sentTo, sleep } from './lib.mjs';
import { sendPrompt, untilLine, untilTrue } from './scenarios.mjs';

const jsonFiles = (ctx, kind) => {
  const dir = path.join(ctx.dataRoot, 'jobs', kind);
  if (!fs.existsSync(dir)) return [];
  return fs.readdirSync(dir).filter(n => n.endsWith('.json')).flatMap(n => {
    try { return [JSON.parse(fs.readFileSync(path.join(dir, n), 'utf8'))]; } catch { return []; }
  });
};
const body = (d) => d?.body;
const run = (ctx, title) => jsonFiles(ctx, 'dag').map(body).find(d => d?.title === title);
const mock = (ctx) => fs.readFileSync(ctx.mockLog, 'utf8').trim().split('\n').map(l => JSON.parse(l));
const record = (ctx, name, value) => {
  ctx.results.push({ name, ...value });
  console.log(JSON.stringify({ name, ...value }));
};

async function newChat(ctx) {
  await sendPrompt(ctx, '/new');
  await sleep(1200);
  await ctx.page.getByLabel('Message', { exact: true }).waitFor();
}

async function sendCommitted(ctx, prompt, timeout = 30000) {
  const mark = ctx.log.mark();
  await sendPrompt(ctx, prompt);
  let finished;
  await untilTrue(() => {
    const records = ctx.log.after(mark);
    const send = sentTo(records);
    const delivery = records.find(r => r.msg === 'conversation.inbox.delivery' &&
      r.state === 'delivered' && r.item_id === send?.commandId);
    finished = delivery && records.find(r => r.msg === 'unit.end' &&
      r.unit_kind === 'message.turn' && r.operation_id === delivery.operation_id &&
      r.fields?.conversation_id === send.conversationId && r.outcome === 'completed' &&
      r.effect_state === 'committed');
    return finished;
  }, timeout, prompt + ' committed turn').catch(() => {});
  return finished;
}

async function checkJobs(ctx, title) {
  const mark = ctx.log.mark();
  await ctx.page.getByRole('tab', { name: 'Jobs' }).first().click();
  await ctx.page.locator('button:visible', { hasText: title }).first().click({ timeout: 15000 });
  const table = ctx.page.getByRole('button', { name: 'Table', exact: true });
  await table.or(ctx.page.getByText('The selected run is unavailable.', { exact: false })).first()
    .waitFor({ timeout: 20000 }).catch(() => {});
  if (await table.isVisible()) await table.click();
  const rows = [...new Set((await ctx.page.locator('body').innerText()).match(/Holly witness task \d\d/g) || [])];
  await ctx.shot('W2-jobs');
  const error = await ctx.page.locator('.dagJobs__main').innerText().catch(() => '');
  record(ctx, 'W2', { rows: rows.length, titles: rows, status: error.slice(0, 240),
    receipt: ctx.log.after(mark).find(r => r.msg === 'jobs bridge read failed') });
}

async function checkChildRetry(ctx, r) {
  const task = r.tasks[0];
  const a = task.attempts?.find(a => a.id === task.current_attempt);
  const child = jsonFiles(ctx, 'child').find(d =>
    d.id === a?.work_origin_id || body(d)?.work_origin_id === a?.work_origin_id);
  await newChat(ctx);
  await sendCommitted(ctx, 'HOLLY retry ' + r.run_id + ' ' + task.id);
  const rows = mock(ctx);
  const call = rows.findLast(r => r.kind === 'holly-call' && r.args.action === 'retry');
  record(ctx, 'W4', { run: r.run_id, task: task.id, attempt: a, child,
    retry: rows.findLast(r => r.kind === 'tool-result' && r.for === call?.id) });
}

async function checkBoard(ctx, r) {
  await ctx.page.getByRole('tab', { name: 'Board' }).first().click();
  const summary = ctx.page.locator('.dagHolds__rulingSummary');
  await summary.waitFor({ timeout: 12000 }).catch(() => {});
  const panel = ctx.page.locator('.dagHolds--rulingInbox');
  if (await summary.isVisible() && await panel.getAttribute('open') === null) await summary.click();
  const card = panel.getByText(r.title, { exact: true }).first();
  await card.waitFor({ timeout: 6000 }).catch(() => {});
  const heading = await summary.innerText({ timeout: 1500 }).catch(() => '');
  await ctx.shot('W5-board');
  record(ctx, 'W5', { run: r.run_id, title: r.title, card: await card.isVisible(),
    state: r.state, openHolds: (r.holds || []).filter(h => !['resolved','closed','cancelled'].includes(h.state)),
    heading, logs: (r.logs || []).slice(-5) });
}

export async function hollyDag(ctx) {
  const mark = ctx.log.mark();
  await sendCommitted(ctx, 'HOLLY route');
  let r = run(ctx, 'Holly forty route');
  const rows = mock(ctx);
  const submission = rows.findLast(r => r.kind === 'holly-call' && r.args.title === 'Holly forty route');
  record(ctx, 'W1', { parentModel: r?.parent_binding?.route_model?.vendor_model_id, run: r?.run_id,
    operation: r?.caller_operation_id, route: submission?.args.route_model,
    bindings: r?.tasks.map(t => [t.key, t.binding?.route_model?.vendor_model_id]),
    toolResult: rows.findLast(r => r.kind === 'tool-result' && r.for === submission?.id),
    mockError: rows.findLast(r => r.kind === 'holly-error') });
  if (!r) {
    await sendCommitted(ctx, 'HOLLY legacy');
    r = run(ctx, 'Holly forty legacy');
  }
  if (r) {
    const during = run(ctx, r.title);
    await newChat(ctx);
    const justBefore = run(ctx, r.title);
    const turn = await sendCommitted(ctx, 'Holly sibling check');
    const after = run(ctx, r.title);
    record(ctx, 'SIBLING', { run: r.run_id, stateBeforeNewChat: during?.state, stateAtSend: justBefore?.state,
      stateAfterCommit: after?.state, turn });
    await checkJobs(ctx, r.title).catch(e => record(ctx, 'W2 error', { error: e.message }));
    await untilTrue(() => ['completed','failed','held'].includes(run(ctx, r.title)?.state), 90000, 'forty-task run settles').catch(() => {});
    r = run(ctx, r.title);
    const refusals = ctx.log.after(mark).filter(l => JSON.stringify(l).includes('operator_grant_missing'));
    record(ctx, 'W3', { run: r.run_id, operation: r.caller_operation_id, state: r.state, states: r.tasks.map(t => t.state),
      refusals: refusals.slice(0, 4), refusalCount: refusals.length, logRotated: ctx.log.rotationSeen,
      workers: mock(ctx).filter(m => m.kind === 'holly-worker').map(m => [m.at, m.model, m.prompt.split('\n')[0]]) });
    if (r.state === 'held') await checkBoard(ctx, r).catch(e => record(ctx, 'W5 error', { error: e.message }));
  }
  if (!ctx.results.some(r => r.name === 'W5' && r.card)) await hollyBoard(ctx);
  if (!r?.tasks?.[0]?.attempts?.some(a => a.results?.some(x => x.source.kind === 'admission_decision'))) {
    await newChat(ctx);
    await sendCommitted(ctx, 'HOLLY refusal');
    await untilTrue(() => ['completed','failed','held'].includes(run(ctx, 'Holly refusal')?.state), 35000, 'effort refusal run settles').catch(() => {});
    const candidate = run(ctx, 'Holly refusal');
    if (candidate) r = candidate;
  }
  if (r) await checkChildRetry(ctx, r);
}

export async function hollyBoard(ctx) {
  await newChat(ctx);
  await sendCommitted(ctx, 'HOLLY held');
  await untilTrue(() => run(ctx, 'Holly held')?.state === 'held', 35000, 'held run without a hold').catch(() => {});
  const held = run(ctx, 'Holly held');
  if (held) {
    await sibling(ctx, 'SIBLING-held', held.title);
    await checkBoard(ctx, held).catch(e => record(ctx, 'W5 error', { error: e.message }));
  }
}

// A plain chat send in a fresh chat while a run or file mutation is in flight.
async function sibling(ctx, name, title) {
  await newChat(ctx);
  const before = title ? run(ctx, title)?.state : undefined;
  const turn = await sendCommitted(ctx, 'Holly sibling check ' + name);
  record(ctx, name, { runState: before, after: title ? run(ctx, title)?.state : undefined,
    turn: turn && { time: turn.time, operation_id: turn.operation_id, outcome: turn.outcome,
      effect_state: turn.effect_state, conversation_id: turn.fields?.conversation_id } });
}

// Delete outside the workspace asks the operator for exact approval. Answer it
// through the dialog, as an operator would, and keep what it showed.
function approveDeletes(ctx, approvals) {
  let stop = false;
  const loop = (async () => {
    while (!stop) {
      const button = ctx.page.getByRole('button', { name: 'Approve this action', exact: true });
      if (await button.isVisible().catch(() => false)) {
        const text = await ctx.page.locator('.askUserDialog').innerText().catch(() => '');
        await ctx.shot('W6-approval');
        await button.click().catch(() => {});
        approvals.push({ at: new Date().toISOString(), dialog: text.slice(0, 600) });
        await sleep(500);
      }
      await sleep(200);
    }
  })();
  return async () => { stop = true; await loop; };
}

export async function hollyFs(ctx) {
  // HOLLY_FS_PARENT puts the files inside the app's workspace root (the package
  // directory), where delete needs no operator approval; the directory is removed
  // at the end. Without it the files go in the scratch data root.
  const root = fs.mkdtempSync(path.join(process.env.HOLLY_FS_PARENT || ctx.dataRoot, 'holly-fs-witness-'));
  const lock = path.join(root, 'lease.txt');
  fs.writeFileSync(lock, 'original\n');
  const script = fileURLToPath(new URL('./holly-lease.py', import.meta.url));
  const holder = spawn('python3', [script, lock], { stdio: ['pipe', 'pipe', 'pipe'] });
  let state = '';
  holder.stdout.on('data', b => { state += b; });
  holder.stderr.on('data', b => { state += b; });
  holder.stdin.on('error', () => {});
  const closed = once(holder, 'close');
  const mark = ctx.log.mark();
  try {
    await untilTrue(() => state.includes('lease-ready'), 5000, 'Linux write lease ready');
    await newChat(ctx);
    await sendPrompt(ctx, 'HOLLY lease ' + root);
    await untilTrue(() => state.includes('lease-blocked'), 20000, 'Gormlin tries to read leased file');
    const blockedAt = new Date().toISOString();
    await sibling(ctx, 'SIBLING-fs');
    await newChat(ctx);
    const approvals = [];
    const stopApproving = approveDeletes(ctx, approvals);
    await sendPrompt(ctx, 'HOLLY fs ' + root);
    const belongs = l => JSON.stringify(l).includes(root);
    const completed = l => belongs(l) && /^fs (write|edit|move|delete file) completed/.test(l.msg);
    await untilLine(ctx, mark, l => completed(l) && l.msg === 'fs delete file completed', 20000);
    const beforeRelease = ctx.log.after(mark).filter(completed);
    const leaseBeforeRelease = state.trim();
    const releasedAt = new Date().toISOString();
    holder.stdin.end();
    await closed;
    await untilLine(ctx, mark, l => completed(l) && l.msg === 'fs delete file completed', 25000);
    await stopApproving();
    const calls = ctx.log.after(mark).filter(l => l.msg === 'unit.end' && l.unit_kind === 'tool.call' &&
      l.fields?.tool === 'fs' && belongs(l)).map(l => ({ operation_id: l.operation_id, tool_call_id: l.fields.tool_call_id,
      action: l.fields.action, started_at: l.started_at, ended_at: l.ended_at, outcome: l.outcome, effect_state: l.effect_state,
      cause: l.cause }));
    record(ctx, 'W6', { lease: state.trim(), leaseBeforeRelease, blockedAt, releasedAt, approvals, beforeRelease,
      afterRelease: ctx.log.after(mark).filter(completed), calls,
      approvalReceipts: ctx.log.after(mark).filter(l => l.msg === 'exact effect approval settled'),
      toolResults: mock(ctx).filter(r => r.kind === 'tool-result' && r.content?.includes(root)) });
    await ctx.shot('W6-fs');
  } finally {
    holder.stdin.end();
    await closed;
    if (process.env.HOLLY_FS_PARENT) fs.rmSync(root, { recursive: true, force: true });
  }
}
