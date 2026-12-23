// Run under WSL: node tools/witness/goal-text.mjs /absolute/package/Gormlin
// Where an active goal's text sits in the requests of a chat: goals are made, paused, resumed and stopped in the real
// UI, a scripted model revises steps, starts a Jobs run and calls tools, and the saved request bodies are compared.
import { execFileSync } from 'node:child_process';
import { sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startRecordingMock, prefixBreak, textOf } from './record-mock.mjs';
import { scratch, withApp, connectCompat, button } from './record-app.mjs';

const run = scratch('goal-text');
const { check } = run;
// Seconds of a background sleep linked to each goal, so the goal waits for it instead of starting turn after turn.
const parked = { A: '901', B: '902', C: '903' };
const sleeping = (goal) => { try { return execFileSync('pgrep', ['-fx', 'sleep ' + parked[goal]]).toString().trim() !== ''; } catch { return false; } };

// Every goal block and every ended line of a request, with the message it is in. System text counts too.
const HEADER = /\[GORMLIN_HOST_GOAL ([^\]]+)\]\n|\[GORMLIN_HOST_GOAL\] The previous goal no longer applies\./g;
const marks = (rec) => rec.body.messages.flatMap((m, at) => [...textOf(m).matchAll(HEADER)].map((hit) => {
  const text = textOf(m).slice(hit.index);
  return { at, role: m.role, goal: hit[1] ? /WITNESS-OBJECTIVE-([A-C])/.exec(text)?.[1] ?? '?' : 'ended', id: hit[1], steps: /WITNESS-STEP/.test(text) };
}));
const short = (rec) => '#' + rec.n + ' ' + rec.phase + ' of ' + rec.body.messages.length + ': ' + (marks(rec).map((m) => m.goal + (m.steps ? '+steps' : '') + '@' + m.at).join(' ') || 'none');
// The same, and what the part after the model's last words adds about the goal.
const says = (rec) => {
  const from = rec.body.messages.findLastIndex((m) => m.role === 'assistant') + 1;
  const tail = rec.body.messages.slice(from).filter((m) => m.role === 'user').map(textOf).join('\n');
  const added = [...marks(rec).filter((m) => m.at >= from).map((m) => m.goal), ...[...tail.matchAll(/"kind":"(goal_\w+|automatic\w+)"/g)].map((k) => 'control ' + k[1])];
  if (tail.includes('Related goal context')) added.push('read-only reference, states ' + [...tail.matchAll(/"state":"(\w+)"/g)].map((s) => s[1]).join());
  return short(rec) + '; new here: ' + (added.join(', ') || 'nothing');
};
const goalID = (rec) => marks(rec).filter((m) => m.id).at(-1)?.id;
const firstUser = (rec) => textOf(rec.body.messages.find((m) => m.role === 'user'));
const isSummary = (rec) => rec.body.messages.some((m) => m.role === 'user' && textOf(m).startsWith('PREVIOUS HISTORICAL SUMMARY (data):'));
const isWorker = (rec) => !isSummary(rec) && firstUser(rec).includes('GT-WORKER-TASK');
const isMain = (rec) => !isSummary(rec) && !isWorker(rec);

const echo = ['exec', { command: 'echo witness' }];
const plans = {
  revise: (rec) => [
    ['jobs', { action: 'goal_progress', goal_id: goalID(rec), summary: 'WITNESS-PROGRESS one' }],
    ['jobs', { action: 'goal_revise', goal_id: goalID(rec), steps: [{ text: 'WITNESS-STEP one', status: 'done' }, { text: 'WITNESS-STEP two', status: 'in_progress' }] }],
  ],
  dag: () => [['dag', { action: 'spec_submit', title: 'witness run', tasks: [{ key: 't1', title: 'witness task', standing_agent_id: 'agent:prime:main', instructions: 'GT-WORKER-TASK reply in one line', depends_on: [] }] }]],
  goal: (rec) => {
    const goal = marks(rec).at(-1).goal;
    return sleeping(goal) ? [] : [['exec', { command: 'sleep ' + parked[goal], background: true }], echo, echo];
  },
  complete: (rec) => [['jobs', { action: 'goal_complete', goal_id: goalID(rec), summary: 'WITNESS-DONE', evidence_refs: ['witness'] }]],
};
const turns = new Map(); // one plan per turn, made at its first request
function answer(rec) {
  if (isSummary(rec)) return { text: 'WITNESS-SUMMARY of the earlier chat.' };
  const { messages } = rec.body;
  const at = messages.findLastIndex((m) => m.role === 'user' && /\bGT [a-z0-9-]+|Goal objective:/.test(textOf(m)));
  if (at < 0) return { text: 'nothing asked' };
  const name = /Goal objective:/.test(textOf(messages[at])) ? 'goal' : /\bGT ([a-z0-9-]+)/.exec(textOf(messages[at]))[1];
  const key = at + JSON.stringify(messages[at]);
  if (!turns.has(key)) turns.set(key, plans[name]?.(rec) ?? []);
  const done = messages.slice(at).flatMap((m) => m.tool_calls ?? []).length;
  const call = turns.get(key)[done];
  return call ? { calls: [call] } : { text: 'answer ' + rec.n + ' to ' + name };
}

const mock = await startRecordingMock({ dir: run.requests, models: [{ id: 'witness-model', object: 'model' }], answer, countTokens: (rec) => Math.ceil(rec.raw.length / 4) });
const inPhase = (p) => mock.records.filter((r) => r.phase === p && isMain(r));
// The requests that hold the phase's own message, without a wake that came before it.
const asked = (p) => inPhase(p).filter((r) => r.body.messages.some((m) => m.role === 'user' && textOf(m).trimStart().startsWith('GT ' + p + '\n')));

await withApp(run, mock, async (ui) => {
  const { page, shot } = ui;
  const at = {}; // host log mark of each phase
  const phase = (name) => { mock.phase = name; at[name] = ui.log.mark(); };
  const say = async (name) => { phase(name); await sendPrompt(ui, 'GT ' + name); await untilTrue(() => asked(name).length > 0, 30000, name + ' reached the model'); await ui.quiet(); };
  const prepared = (name) => ui.log.after(at[name]).filter((r) => r.msg === 'message.provider_context_prepared');
  const where = (name, next) => { const rows = prepared(name); const cut = next ? prepared(next).length : 0; return rows.slice(0, rows.length - cut).map((r) => r.goal_policy_location); };
  const openGoals = async () => { // the button's name counts the current goals, so lib.mjs's exact name does not find it here
    if (!await page.locator('#goals-panel').isVisible()) await page.locator('button.goals__trigger').first().click();
    await page.locator('#goals-panel').waitFor();
  };
  const newGoal = async (letter) => {
    await openGoals();
    await button(page, 'New goal').click();
    await page.getByLabel('Objective').fill('WITNESS-OBJECTIVE-' + letter);
    await page.getByLabel('Completion criteria').fill('WITNESS-CRITERION-' + letter);
    await page.getByLabel('Constraints').fill('WITNESS-CONSTRAINT-' + letter);
    await button(page, 'Create goal').click();
  };
  const press = async (word, gone) => {
    await openGoals();
    const b = page.locator('#goals-panel button', { hasText: new RegExp('^' + word + '$') }).first();
    await b.click();
    await page.locator('#goals-panel button', { hasText: new RegExp('^' + gone + '$') }).first().waitFor({ state: 'detached' });
    await sleep(1500);
    await shot(mock.phase + '-' + word.replace(' ', '-').toLowerCase());
    await button(page, 'Close goals').click();
  };

  await connectCompat(ui, 'witness-model');
  await sendPrompt(ui, 'GT hello');
  await page.getByText(/^answer \d+ to hello/).waitFor();
  await page.getByRole('button', { name: /^Permission tier:/ }).click();
  await page.getByRole('option', { name: /^Full/ }).click();
  await ui.quiet();
  await say('plain-0');

  phase('created');
  await newGoal('A');
  await untilTrue(() => inPhase('created').length >= 4, 60000, 'the goal turn made its three tool calls');
  await ui.quiet();
  await shot('created');
  await button(page, 'Close goals').click();
  const one = inPhase('created');
  check('1 the first request of the goal turn has the goal text once', marks(one[0]).length === 1 && marks(one[0])[0].goal === 'A', short(one[0]));
  check('1 three tool calls later there is still one copy', one.length === 4 && one.every((r) => marks(r).length === 1), one.map(short));

  await say('plain-2');
  const two = asked('plain-2')[0];
  check('2 a new turn with the same goal adds no copy', marks(two).length === 1 && marks(two)[0].at === marks(one[0])[0].at, short(two));

  await say('revise');
  await say('plain-3');
  const three = asked('plain-3')[0];
  const m3 = marks(three);
  check('3 after progress and new steps the next request has the new text once more, at the end', m3.length === 2 && m3[1].steps && !m3[0].steps
    && m3[1].at === three.body.messages.findLastIndex((m) => m.role === 'user'), { revise: inPhase('revise').map(short), next: short(three), saved: goalAnswers() });

  phase('dag');
  await sendPrompt(ui, 'GT dag');
  await untilTrue(() => mock.records.some(isWorker), 90000, 'the worker asked the model');
  await ui.quiet(8000);
  await shot('dag');
  const worker = mock.records.filter(isWorker);
  const seen = worker.map((r) => ['CONSTRAINT-A', 'OBJECTIVE-A', 'CRITERION-A', 'STEP', 'PROGRESS'].filter((w) => r.raw.includes('WITNESS-' + w)).join(' '));
  check('8 the worker sees the constraint and not the objective, criteria, steps or progress', seen.length > 0 && seen.every((s) => s === 'CONSTRAINT-A'), { seen, goalText: marks(worker[0]).length });

  phase('pause');
  await press('Pause', 'Pause');
  await sleep(2000);
  await say('paused');
  phase('resume');
  await press('Resume', 'Resume');
  await ui.quiet(6000);
  await say('resumed');
  const last = (r) => marks(r).at(-1)?.goal;
  check('4 while paused the last word on the goal is that it no longer applies', inPhase('paused').length > 0 && inPhase('paused').every((r) => last(r) === 'ended'), inPhase('paused').map(says));
  check('4 after Resume the last word is the goal again', [...inPhase('resume'), ...inPhase('resumed')].length > 0 && [...inPhase('resume'), ...inPhase('resumed')].every((r) => last(r) === 'A'),
    [...inPhase('resume'), ...inPhase('resumed')].map(says));

  const before = marks(mock.records.filter(isMain).at(-1)).length;
  phase('stop');
  await press('Stop goal', 'Stop goal');
  await sleep(2000);
  await say('stopped-1');
  await say('stopped-2');
  const [s1, s2] = [asked('stopped-1')[0], asked('stopped-2')[0]];
  check('5 after Stop one line says the goal ended', marks(s1).length === before + 1 && last(s1) === 'ended', [...inPhase('stop'), ...inPhase('stopped-1')].map(says));
  check('5 the next turn adds nothing', marks(s2).length === marks(s1).length, says(s2));

  phase('second');
  await newGoal('B');
  await untilTrue(() => inPhase('second').length >= 4, 60000, 'the second goal ran a turn');
  await ui.quiet();
  const b = marks(inPhase('second')[0]);
  check('6 a second goal is there once and the first stays named as ended', b.filter((m) => m.goal === 'B').length === 1 && b.at(-1).goal === 'B' && b.at(-2).goal === 'ended', short(inPhase('second')[0]));
  await button(page, 'Close goals').click();
  await say('complete');
  phase('replaced');
  await newGoal('C'); // no message in between: the model has not been told that B no longer applies
  await untilTrue(() => inPhase('replaced').length >= 4, 60000, 'the third goal ran a turn');
  await ui.quiet();
  await button(page, 'Close goals').click().catch(() => {});
  const c = marks(inPhase('replaced')[0]);
  check('6 a goal made right after the last one was completed is there once, after one line that ends the other', c.slice(-3).map((m) => m.goal).join() === 'B,ended,C' && c.filter((m) => m.goal === 'C').length === 1, short(inPhase('replaced')[0]));

  phase('compact');
  await sendPrompt(ui, '/compact summarize');
  await untilTrue(() => ui.log.after(at.compact).some((r) => r.msg === 'message: conversation context compacted'), 60000, 'the chat was compacted');
  await ui.quiet();
  await shot('compacted');
  phase('restart');
  await ui.restart();
  await ui.quiet(8000);
  await say('after-restart');
  await shot('after-restart');
  const late = [...inPhase('compact'), ...inPhase('restart'), ...inPhase('after-restart')];
  check('7 after a compaction the goal text is there once, and once after a restart', inPhase('after-restart').length > 0 && late.length > 1
    && late.every((r) => marks(r).length === 1 && last(r) === 'C'), late.map(short));

  // The main check, on every neighbouring pair of the chat without a compaction between them.
  const main = mock.records.filter((r) => isMain(r) && r.phase !== 'start');
  const pairs = main.slice(1).map((r, i) => [main[i], r]).filter(([, r]) => r !== inPhase('compact')[0]);
  const breaks = pairs.map(([x, y]) => prefixBreak(x, y)).filter(Boolean);
  for (const x of breaks) console.log('PREFIX ' + JSON.stringify(x));
  check('0 every request only grows', pairs.length > 20 && breaks.length === 0, { pairs: pairs.length, breaks: breaks.map((x) => `#${x.earlier} ${x.earlierPhase} -> #${x.later} ${x.phase}: ` + x.why.map((w) => w.part + (w.index ?? '') + ' ' + moved(w) + (w.bytesAfter ? ', ' + w.bytesAfter + ' bytes after it' : '')).join()) });

  const order = Object.keys(at);
  const places = Object.fromEntries(order.map((p, i) => [p, where(p, order[i + 1])]));
  const only = (p, w) => places[p].length > 0 && places[p].every((x) => x === w);
  check('9 goal_policy_location says what the requests show', only('created', 'turn') && only('plain-2', 'retained') && only('plain-3', 'turn') && only('paused', 'ended')
    && [...places.stop, ...places['stopped-1']].join() === 'ended' && places['stopped-2'].every((x) => x === 'none') && only('second', 'turn') && /^(retained,?)+(ended)?$/.test(places.complete.join()) && only('replaced', 'turn') && only('after-restart', 'retained'), places);
});

// Which text moved, by the words around the first difference. The PR names the first three.
function moved(w) {
  const words = w.earlier + w.later;
  if (w.role === 'system' && words.includes('GORMLIN_HOST_CONTROL block is')) return 'goal-control guidance';
  if (w.role === 'system' && /checkpoint/i.test(words)) return 'checkpoint text';
  if (w.role === 'system' && /preparation/i.test(words)) return 'preparation note';
  if (w.earlier?.includes('current_operation') && w.later.includes('historical_operation')) return 'control block rewritten from current_operation to historical_operation';
  return 'something else';
}

// What the goal tool answered to the progress and the revision.
function goalAnswers() {
  const rec = inPhase('revise').at(-1);
  return rec.body.messages.filter((m) => m.role === 'tool').slice(-2).map((m) => textOf(m).slice(0, 120));
}
