import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build, normalizePath } from 'vite';

// Drives the real "Add to goal." control through the click path, with React's
// hooks served by tests/fixtures/hookHarness.ts. The old per-client reservation
// registry (src/jobs/goalTagSession.ts) was deleted by 71a76a4d6: the host answers
// a repeat tag with "already_tagged", so the control holds nothing and asks nothing.
const harness = normalizePath(fileURLToPath(new URL('./fixtures/hookHarness.ts', import.meta.url)));
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  plugins: [{ name: 'hook-harness', enforce: 'pre',
    resolveId: (id, importer) => id === 'react' && importer && !importer.includes('node_modules') ? harness : null }],
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/goalTagHold.tsx', import.meta.url)), formats: ['es'], fileName: 'goal-tag-hold' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { goalTag, renderHook, bridgeFailure } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// The host's own words for a tag that landed, and for one that already had (internal/goalruntime/job_tag.go).
const ADDED = 'the goal waits for this job and continues on its result; stopping the goal cancels it';
const ALREADY = "the job already was this goal's work; nothing changed";
const LONG = 'Ship every active goal tag from the Jobs surface without ever asking the operator to confirm anything';
const goals = [
  { goal_id: 'goal-1', standing_agent_id: 'agent-1', objective: 'Ship the goal tag control', revision: 3 },
  { goal_id: 'goal-2', standing_agent_id: 'agent-2', objective: LONG, revision: 1 },
];

const never = () => new Promise(() => undefined);
function host({ active = goals, choices, tag } = {}) {
  const sent = [], events = [];
  const client = {
    jobsGoalChoices: choices ?? (async () => ({ goals: active })),
    jobsGoalTag: async (request) => { sent.push(request); return tag ? tag(request) : { outcome: 'tagged', effect: ADDED }; },
    uiEvent: async (event) => { events.push(event); return {}; },
  };
  return { client, sent, events };
}

function* walk(node) {
  if (Array.isArray(node)) { for (const item of node) yield* walk(item); return; }
  if (!node || typeof node !== 'object' || !('props' in node)) return;
  yield node;
  yield* walk(node.props.children);
}
const find = (tree, match) => [...walk(tree)].find(match);
const textOf = (node) => Array.isArray(node) ? node.map(textOf).join('')
  : typeof node === 'string' ? node : node && typeof node === 'object' && 'props' in node ? textOf(node.props.children) : '';
const named = (name) => (node) => typeof node.props.className === 'string' && node.props.className.split(' ').includes(name);

async function mount({ client, running = true, jobId = 'run-1' } = {}) {
  const hook = await renderHook(() => goalTag(client, jobId, running));
  const button = () => find(hook.current, named('jobs__goal-tag-button'));
  const choices = () => [...walk(hook.current)].filter(named('jobs__goal-tag-choice'));
  const status = () => find(hook.current, (node) => node.props.role === 'status' || node.props.role === 'alert');
  const open = async () => { button().props.onClick(); await hook.settle(); };
  const pick = async (index = 0) => { choices()[index].props.onClick(); await hook.settle(); };
  return { hook, button, choices, status, open, pick, shown: () => textOf(hook.current) };
}

test('the Add to goal. button names its cause and never asks to confirm', async () => {
  const missing = await mount();
  assert.equal(textOf(missing.button()), 'Add to goal.');
  assert.equal(missing.button().props.disabled, true);
  assert.equal(missing.button().props.title, 'The native host is unavailable.');

  const ended = await mount({ client: host().client, running: false });
  assert.equal(ended.button().props.disabled, true);
  assert.equal(ended.button().props.title, 'This job has ended; only a running job can be added to a goal.');

  const none = await mount({ client: host({ active: [] }).client });
  assert.equal(none.button().props.disabled, true);
  assert.equal(none.button().props.title, 'No goal is active. Create or resume a goal first.');

  const reading = await mount({ client: host({ choices: never }).client });
  assert.equal(reading.button().props.disabled, true);
  assert.equal(reading.button().props.title, 'Reading active goals.');

  const ready = await mount({ client: host().client });
  assert.equal(ready.button().props.disabled, false);
  assert.equal(ready.button().props.title, 'Make the goal wait for this job and continue on its result');
  // 71a76a4d6 Rule 2: no unconfirmed/pending/reservation/refresh prompt survives.
  for (const view of [missing, ended, none, reading, ready]) assert.doesNotMatch(view.shown(), /confirm|reserv|pending|refresh|unconfirmed/i);
});

test('choosing a goal sends exactly one tag at the click and reports the host receipt', async () => {
  const target = host();
  const view = await mount({ client: target.client });
  await view.open();
  assert.equal(view.button().props['aria-expanded'], true);
  assert.equal(view.choices().length, 2);
  await view.pick(0);
  assert.deepEqual(target.sent, [{ job_id: 'run-1', goal_id: 'goal-1', standing_agent_id: 'agent-1' }], 'one send, with the choice as made');
  assert.equal(view.status().props.role, 'status');
  assert.equal(textOf(view.status()), `Added to goal "Ship the goal tag control". ${ADDED.charAt(0).toUpperCase()}${ADDED.slice(1)}.`);
  assert.deepEqual(target.events, [], 'a tag that landed needs no warning');
  assert.equal(view.button().props['aria-expanded'], false, 'the list closed; nothing was left held');
  assert.equal(view.button().props.disabled, false, 'the next tag is free to be sent');
});

test('a repeat tag reads as the host answering Already part of goal', async () => {
  const target = host({ tag: async () => ({ outcome: 'already_tagged', effect: ALREADY }) });
  const view = await mount({ client: target.client });
  await view.open();
  await view.pick(0);
  await view.open();
  await view.pick(0);
  assert.equal(target.sent.length, 2, 'the second click is sent, not refused by a client-side hold');
  assert.equal(textOf(view.status()), `Already part of goal "Ship the goal tag control". The job already was this goal's work; nothing changed.`);
  assert.equal(view.status().props.role, 'status');
});

// The host refuses with the real bridge shape: a BridgeFailure object whose message is the host's own words, which is
// what bridge/client.ts rejects a refused request with (client.ts:160-169). A plain Error here would leave the
// component's structured-message handling (src/jobs/JobGoalTag.tsx:7) unexercised.
test('a failed tag says the host words, keeps the cause in a ui event, and the retry is simply sent', async () => {
  const refusal = 'ERR-GOAL-NOT-ACTIVE: goal "goal-1" is no longer active';
  let attempt = 0;
  const target = host({ tag: async () => { attempt += 1; if (attempt === 1) throw bridgeFailure('ERR-GOAL-NOT-ACTIVE', refusal); return { outcome: 'tagged', effect: ADDED }; } });
  const view = await mount({ client: target.client });
  await view.open();
  await view.pick(0);
  assert.equal(view.status().props.role, 'alert');
  assert.equal(textOf(view.status()), refusal, 'the host message in plain words, not replaced by ceremony');
  assert.doesNotMatch(textOf(view.status()), /The goal request failed/, 'the structured refusal is not swallowed by the generic fallback');
  assert.deepEqual(target.events, [{ level: 'warn', event: 'jobs.goal_tag_failed', surface: 'jobs', cause: refusal, fields: { job_id: 'run-1', goal_id: 'goal-1' } }],
    'the logged cause is the host message, not the fallback');
  assert.equal(view.button().props.disabled, false, 'a failure holds nothing back');
  await view.open();
  await view.pick(0);
  assert.equal(target.sent.length, 2, 'the next try reaches the host');
  assert.equal(view.status().props.role, 'status');
  assert.equal(textOf(view.status()), `Added to goal "Ship the goal tag control". ${ADDED.charAt(0).toUpperCase()}${ADDED.slice(1)}.`);
});

test('active goals that cannot be read are said plainly and logged', async () => {
  const target = host({ choices: async () => { throw bridgeFailure('ERR-BRIDGE-NO-REPLY', 'ERR-BRIDGE-NO-REPLY: the host did not answer'); } });
  const view = await mount({ client: target.client });
  assert.equal(view.status().props.role, 'alert');
  assert.equal(textOf(view.status()), 'Active goals could not be read. ERR-BRIDGE-NO-REPLY: the host did not answer');
  assert.deepEqual(target.events, [{ level: 'warn', event: 'jobs.goal_choices_failed', surface: 'jobs', cause: 'ERR-BRIDGE-NO-REPLY: the host did not answer', fields: { job_id: 'run-1' } }]);
  assert.equal(view.button().props.disabled, true);
});

test('a long goal objective is shortened with a plain stop, not an ellipsis', async () => {
  const view = await mount({ client: host().client });
  await view.open();
  const labels = view.choices().map((choice) => textOf(choice));
  assert.equal(labels[0], 'Ship the goal tag control');
  assert.equal(labels[1], `${LONG.slice(0, 72)}.`, 'the 72-character cut ends in a period');
  assert.equal(labels[1].length, 73);
  assert.doesNotMatch(view.shown(), /\u2026/);
});
