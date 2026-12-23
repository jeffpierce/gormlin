// Run under WSL: node tools/witness/task-complete.mjs /absolute/package/Gormlin
// How a Jobs task ends in the running app: with task_complete, at max_turns, after three turns without a successful tool
// call, and through a forceful steer while the worker's command runs. A scripted model plays the chat and every worker.
import { execFileSync } from 'node:child_process';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startRecordingMock, prefixBreak, textOf } from './record-mock.mjs';
import { scratch, withApp, connectCompat } from './record-app.mjs';

const run = scratch('task-complete');
const { check } = run;
const STEER_SLEEP = '904';
const sleeping = () => { try { return execFileSync('pgrep', ['-fx', 'sleep ' + STEER_SLEEP]).toString().trim() !== ''; } catch { return false; } };
const NUDGE = /is still open: your last turn ended without task_complete/;

const users = (rec) => rec.body.messages.filter((m) => m.role === 'user').map(textOf);
const workerName = (rec) => /TC-WORKER-([a-z0-9]+)/.exec(users(rec)[0] ?? '')?.[1];
const toolText = (rec) => rec.body.messages.filter((m) => m.role === 'tool').map(textOf);
const hasTool = (rec, name) => (rec.body.tools ?? []).some((t) => t.function?.name === name);
const calledSince = (messages, at, name) => messages.slice(at).some((m) => m.tool_calls?.some((c) => c.function.name === name));

const task = (key, extra = {}) => ({ key, title: 'witness ' + key, standing_agent_id: 'agent:prime:main', instructions: 'TC-WORKER-' + key + ' does the scripted work', depends_on: [], ...extra });
const submit = (name, tasks) => () => ['dag', { action: 'spec_submit', title: 'witness ' + name, tasks }];
const runID = (rec) => toolText(rec).map((t) => /"run_id":"([0-9a-f]{32})"/.exec(t)?.[1]).filter(Boolean).at(-1);
const status = (rec) => ['dag', { action: 'status', run_id: runID(rec) }];
const plans = {
  finish: [submit('finish', [task('first'), task('second', { depends_on: ['first'] })])],
  cap: [submit('cap', [task('capped', { max_turns: 1 }), task('aftercap', { depends_on: ['capped'] })])],
  idle: [submit('idle', [task('idle')])],
  steer: [submit('steer', [task('steered')])],
  hold: [submit('hold', [task('holder')])],
  correct: [status, (rec) => ['jobs', { action: 'worker_steer', operation_id: /"operation_id":"([0-9a-f]{32})"/.exec(toolText(rec).at(-1))?.[1], mode: 'forceful', text: 'TC-CORRECTION stop waiting and finish' }]],
  status: [status],
};

const echo = { calls: [['exec', { command: 'echo witness' }]] };
function worker(rec, name) {
  const { messages } = rec.body;
  const at = messages.findLastIndex((m) => m.role === 'user');
  const last = textOf(messages[at]);
  const did = (tool) => calledSince(messages, at, tool);
  const finish = (report, words) => did('task_complete') ? { text: words } : { calls: [['task_complete', { report }]] };
  if (name === 'first') return NUDGE.test(last) ? finish('TC-REPORT everything is done', 'TC-CLOSING words') : did('exec') ? { text: 'TC-UNFINISHED continue later' } : echo;
  if (name === 'capped') return did('exec') ? { text: 'TC-CAPPED words' } : echo;
  if (name === 'idle') return { text: 'TC-IDLE words' };
  if (name === 'steered') return /TC-CORRECTION/.test(users(rec).join('\n')) ? finish('TC-REPORT corrected', 'TC-CORRECTED words') : did('exec') ? { text: 'TC-SLEEP over' } : { calls: [['exec', { command: 'sleep ' + STEER_SLEEP, timeout_seconds: 1200 }]] };
  if (name === 'holder' && !/TC-CORRECTION/.test(users(rec).join('\n'))) {
    if (!hasTool(rec, 'dag')) return { calls: [['tool_search', { query: 'select:dag' }]] };
    return did('dag') ? { text: 'TC-HOLD over' } : { calls: [['dag', { action: 'task_hold', question: 'TC-QUESTION left or right?', evidence: 'none' }]] };
  }
  return finish('TC-REPORT ' + name, 'closing ' + name);
}
function answer(rec) {
  const name = workerName(rec);
  if (name) return worker(rec, name);
  const { messages } = rec.body;
  const at = messages.findLastIndex((m) => m.role === 'user' && /^\s*TC [a-z]+/.test(textOf(m)));
  if (at < 0) return { text: 'nothing asked' };
  const plan = plans[/^\s*TC ([a-z]+)/.exec(textOf(messages[at]))[1]];
  const next = plan[messages.slice(at).flatMap((m) => m.tool_calls ?? []).length];
  return next ? { calls: [next(rec)] } : { text: 'answer ' + rec.n };
}

const mock = await startRecordingMock({ dir: run.requests, models: [{ id: 'witness-model', object: 'model' }], answer, countTokens: (rec) => Math.ceil(rec.raw.length / 4) });
const of = (name) => mock.records.filter((r) => workerName(r) === name);
const main = () => mock.records.filter((r) => !workerName(r));

await withApp(run, mock, async (ui) => {
  const { page, shot } = ui;
  const start = ui.log.mark();
  const judged = (mark) => ui.log.after(mark).filter((r) => r.msg === 'DAG worker turn judged');
  const say = async (name) => { mock.phase = name; const m = ui.log.mark(); await sendPrompt(ui, 'TC ' + name + '\n'); return m; };
  const ended = async (mark, n, what) => { await untilTrue(() => judged(mark).filter((r) => r.decision !== 'open').length >= n, 90000, what); await ui.quiet(5000); };
  const decisions = (mark) => judged(mark).map((r) => r.decision + '@' + r.turn + (r.ended_by ? ':' + r.ended_by : ''));
  // The compact status the model gets.
  const statusNow = async () => {
    const before = mock.records.length;
    await say('status');
    const answered = () => mock.records.slice(before).find((r) => !workerName(r) && r.body.messages.at(-1).role === 'tool');
    await untilTrue(answered, 30000, 'the status reached the model');
    await ui.quiet();
    return JSON.parse(toolText(answered()).at(-1));
  };
  const jobsRow = async (title, taskTitle, name) => {
    await page.getByRole('tab', { name: 'Jobs' }).first().click();
    await page.locator('button:visible', { hasText: title }).first().click();
    const table = page.getByRole('button', { name: 'Table', exact: true });
    if (await table.isVisible().catch(() => false)) await table.click();
    const row = page.locator('tr', { has: page.locator('th[scope=row] button', { hasText: taskTitle }) }).first();
    await row.waitFor({ state: 'visible', timeout: 20000 });
    const text = (await row.innerText()).replace(/\s+/g, ' ').trim();
    await shot(name);
    return text;
  };
  await connectCompat(ui, 'witness-model');

  // A turn without task_complete, then one with it.
  let m = await say('finish');
  await ended(m, 2, 'both tasks of the first run ended');
  const first = of('first'), second = of('second');
  const nudgeAt = first.findIndex((r) => NUDGE.test(users(r).at(-1)));
  check('a turn without task_complete leaves the task open and the next one finishes it', decisions(m).join() === 'open@1,finished@2,finished@1', decisions(m));
  check('the worker has task_complete from its first request, the chat never', first.length > 0 && hasTool(first[0], 'task_complete') && !main().some((r) => hasTool(r, 'task_complete')), { worker: first[0] && hasTool(first[0], 'task_complete'), chat: main().filter((r) => hasTool(r, 'task_complete')).length });
  check('the next turn starts in the same worker chat with a short host message', nudgeAt > 0 && users(first[nudgeAt]).length === 2, nudgeAt < 0 ? 'no such turn' : users(first[nudgeAt]).at(-1).slice(0, 400));
  check('the next turn repeats the earlier request unchanged, so the provider cache holds', nudgeAt > 0 && prefixBreak(first[nudgeAt - 1], first[nudgeAt]) === null, nudgeAt > 0 ? prefixBreak(first[nudgeAt - 1], first[nudgeAt]) ?? 'only grew' : 'no such turn');
  const completeAt = first.findIndex((r) => calledSince(r.body.messages, 0, 'task_complete'));
  check('the dependent starts after task_complete and gets the report and the closing words', second.length > 0 && second[0].n > first[completeAt]?.n && /TC-REPORT everything is done/.test(users(second[0])[0]) && /TC-CLOSING words/.test(users(second[0])[0]), { firstOfSecond: second[0]?.n, completed: first[completeAt]?.n, brief: users(second[0] ?? first[0])[0].slice(-700) });
  const told = users(main().at(-1)).filter((t) => t.includes('TC-REPORT everything is done') && !t.trimStart().startsWith('TC '));
  check('the chat gets one result for the task: the report, the closing words and what the turn before said', told.length === 1 && /TC-REPORT[^"]*TC-CLOSING words[^"]*TC-UNFINISHED/.test(told[0]), { results: told.length, text: /"blocks":.{0,400}/.exec(told[0] ?? '')?.[0] });
  const row = await jobsRow('witness finish', 'witness first', 'finish-jobs');
  check('Jobs shows the turn the task ended on', /turn 2/.test(row), row);

  // max_turns
  m = await say('cap');
  await ended(m, 1, 'the capped task ended');
  let now = await statusNow();
  const capped = now.tasks.find((t) => t.key === 'capped'), after = now.blocked?.find((t) => t.key === 'aftercap');
  check('max_turns 1 fails the task after one turn', decisions(m)[0] === 'not_finished@1:max_turns' && capped?.state === 'failed' && of('capped').every((r) => users(r).length === 1), { decisions: decisions(m), task: capped });
  check('the status says not_finished and the turn count', /not_finished/.test(JSON.stringify(capped)) && capped?.turn === 1 && capped?.max_turns === 1, capped);
  check('its dependent does not start and says why', of('aftercap').length === 0 && after?.blocked_by[0].key === 'capped', after ?? 'not listed as blocked');
  const capRow = await jobsRow('witness cap', 'witness capped', 'cap-jobs');
  check('Jobs shows turn 1 of 1', /turn 1 of 1/.test(capRow), capRow);

  // Three turns without a successful tool call
  m = await say('idle');
  await ended(m, 1, 'the idle task ended');
  check('three turns without a tool call end the task', decisions(m).join() === 'open@1,open@2,not_finished@3:no_progress' && of('idle').length === 3, { decisions: decisions(m), requests: of('idle').length });

  // A forceful steer while the worker's command runs
  m = await say('steer');
  await untilTrue(sleeping, 60000, 'the worker waits in its command');
  await ui.quiet(3000);
  await say('correct');
  await untilTrue(() => judged(m).some((r) => r.decision !== 'open') || of('steered').some((r) => /TC-CORRECTION/.test(users(r).join('\n'))), 60000, 'the steer reached the worker or ended its task').catch(() => {});
  await sleep(4000);
  await ui.quiet(4000);
  now = await statusNow();
  const steered = now.tasks[0];
  check('a forceful steer stops the command and the worker finishes the same attempt', !sleeping() && steered.state === 'completed' && steered.attempts === 1, { sleeping: sleeping(), decisions: decisions(m), task: steered });
  check('the correction reaches the worker', of('steered').some((r) => /TC-CORRECTION/.test(users(r).join('\n'))), of('steered').map((r) => r.n + ': ' + users(r).at(-1).slice(0, 160)));
  const carried = of('steered').find((r) => /TC-CORRECTION/.test(users(r).at(-1)));
  check('the next turn opens with the correction and keeps what the first turn did', Boolean(carried) && users(carried).length === 2 && calledSince(carried.body.messages, 0, 'exec'), carried ? users(carried).map((u) => u.slice(0, 120)) : 'no such turn');
  check('the steer says it interrupted the turn', /"disposition":"interrupted"/.test(toolText(main().find((r) => r.phase === 'correct' && /worker_steer/.test(JSON.stringify(r.body.messages.at(-2)))) ?? main()[0]).at(-1) ?? ''), toolText(main().filter((r) => r.phase === 'correct').at(-1) ?? main()[0]).at(-1)?.slice(0, 600));
  const results = users(main().at(-1)).filter((t) => t.includes('child-result') && /TC-SLEEP|TC-REPORT corrected/.test(t));
  check('the chat gets one result, after task_complete', results.length === 1 && /TC-REPORT corrected/.test(results[0]), results.map((r) => r.slice(-400)));
  await jobsRow('witness steer', 'witness steered', 'steer-jobs');

  // A forceful steer while the worker's question waits for an answer
  m = await say('hold');
  await untilTrue(() => users(main().at(-1)).some((t) => /TC-QUESTION/.test(t)), 60000, 'the hold notice reached the chat');
  await ui.quiet(3000);
  mock.phase = 'correct-hold';
  await sendPrompt(ui, 'TC correct\n');
  await untilTrue(() => judged(m).some((r) => r.decision !== 'open' && r.decision !== 'interrupted_by_steer'), 60000, 'the steered holder ended').catch(() => {});
  await ui.quiet(4000);
  now = await statusNow();
  const reply = toolText(main().filter((r) => r.phase === 'correct-hold').at(-1) ?? main()[0]).join('\n');
  check('a forceful steer withdraws the open question and names it', /"withdrawn_hold":\{[^}]*TC-QUESTION/.test(reply), reply.slice(-600));
  check('the worker then finishes the same attempt', now.tasks[0].key === 'holder' && now.tasks[0].state === 'completed' && now.tasks[0].attempts === 1 && now.holds.length === 0, { decisions: decisions(m), task: now.tasks[0], holds: now.holds });

  const bad = ui.log.after(start).filter((r) => r.level === 'ERROR');
  check('no error in the host log', bad.length === 0, bad.map((r) => r.msg).slice(0, 5));
});
