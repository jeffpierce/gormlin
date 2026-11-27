import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build, normalizePath } from 'vite';

// Drives the real "Add to goal." control through the click path, with React's
// hooks served by tests/fixtures/hookHarness.ts. The old per-client reservation
// registry (src/jobs/goalTagSession.ts) was deleted by 71a76a4d6: the host answers
// a repeat tag with "already_tagged", so the control holds nothing and asks nothing.
// The component's own 'react' imports get the harness; the bridge client the fixture
// also bundles keeps the real React it pulls in for useSyncExternalStore.
const harness = normalizePath(fileURLToPath(new URL('./fixtures/hookHarness.ts', import.meta.url)));
const component = normalizePath(fileURLToPath(new URL('../src/jobs/JobGoalTag.tsx', import.meta.url)));
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  plugins: [{ name: 'hook-harness', enforce: 'pre',
    resolveId: (id, importer) => id === 'react' && normalizePath(importer ?? '').endsWith(component) ? harness : null }],
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/goalTagHold.tsx', import.meta.url)), formats: ['es'], fileName: 'goal-tag-hold' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { goalTag, goalHost, seamMessage, renderHook, Schema, SchemaJobsGoalChoices, SchemaJobsGoalTag } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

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

// The host refuses a tag for a goal that is no longer active: seam.TypedError{Code: CodeJobConflict,
// Message: "goal %s is %s; a job can be added only to an active goal, so resume it first"}
// (internal/goalruntime/job_tag.go:89), whose Error() is "ERR-JOB-CONFLICT: <that message>" and which the jobs
// route sends as the bridge error's message (internal/bridge/route_jobs.go:60). The page's own client turns that
// reply into a rejection (client.ts handleInbound -> pendingRequests.settle, which tags it delivery:'uncertain'),
// so the refusal here is the product's, not a stand-in.
const JOB_CONFLICT = 'ERR-JOB-CONFLICT';
const NO_REPLY = 'No correlated host reply arrived before the deadline.';
const INACTIVE = seamMessage(JOB_CONFLICT, 'goal goal-1 is paused; a job can be added only to an active goal, so resume it first');
const tagRequests = (target) => target.sent.filter((env) => env.schema_version === SchemaJobsGoalTag);
const lastTag = (target) => tagRequests(target).at(-1);

test('a refused tag says the host words, keeps the cause in a ui event, and the retry is simply sent', async () => {
  const target = goalHost({ goals });
  const rejected = [];
  const client = { ...target.client, jobsGoalTag: async (request) => {
    try { return await target.client.jobsGoalTag(request); }
    catch (failure) { rejected.push(failure); throw failure; }
  } };
  const view = await mount({ client });
  await view.open();
  await view.pick(0);
  target.refuse(lastTag(target), JOB_CONFLICT, INACTIVE);
  await view.hook.settle();
  assert.equal(view.status().props.role, 'alert');
  assert.equal(textOf(view.status()), INACTIVE, 'the host message in plain words, not replaced by ceremony');
  assert.doesNotMatch(textOf(view.status()), /The goal request failed/, 'the structured refusal is not swallowed by the generic fallback');
  assert.equal(rejected.length, 1);
  assert.equal(rejected[0].code, JOB_CONFLICT);
  assert.equal(rejected[0].message, INACTIVE);
  assert.equal(rejected[0].schema_version, Schema.BridgeError, 'a refusal comes back on the bridge error schema');
  assert.equal(rejected[0].cause_type, 'revision-conflict', "ERR-JOB-CONFLICT is the host's revision-conflict refusal (internal/bridge/refusal_cause_map.go:41)");
  assert.equal(rejected[0].delivery, 'uncertain', 'the client marks a refused host answer uncertain, not unsent (pendingRequests.ts:25)');
  assert.deepEqual(target.uiEvents(), [{ level: 'warn', event: 'jobs.goal_tag_failed', surface: 'jobs', cause: INACTIVE, fields: { job_id: 'run-1', goal_id: 'goal-1' } }],
    'the logged cause is the host message, not the fallback');
  assert.equal(view.button().props.disabled, false, 'a failure holds nothing back');
  await view.open();
  await view.pick(0);
  assert.equal(tagRequests(target).length, 2, 'the next try reaches the host');
  target.reply(lastTag(target), { goal_id: 'goal-1', goal_revision: 4, job_id: 'run-1', job_kind: 'command', outcome: 'tagged', effect: ADDED });
  await view.hook.settle();
  assert.equal(view.status().props.role, 'status');
  assert.equal(textOf(view.status()), `Added to goal "Ship the goal tag control". ${ADDED.charAt(0).toUpperCase()}${ADDED.slice(1)}.`);
});

test('active goals that cannot be read are said plainly and logged', async () => {
  // No goal list ever arrives: the page waits on the host, and what fails the read is the client's own
  // reply deadline (pendingRequests.ts:35, the deadline jobsClient.ts:65 sets at 30_000 ms). That failure
  // keeps the request's schema, so a caller reading it sees the picker read, not the bridge error schema.
  // The production jobsGoalChoices() runs unchanged. Only the clock is shortened: a 30-second timer is
  // started as a few milliseconds, and the test records that the client really asked for 30_000.
  const realSetTimeout = globalThis.setTimeout;
  const deadlines = [];
  globalThis.setTimeout = (fn, ms, ...rest) => {
    if (ms === 30_000) { deadlines.push(ms); return realSetTimeout(fn, 5, ...rest); }
    return realSetTimeout(fn, ms, ...rest);
  };
  const failures = [];
  let view, events, picker;
  try {
    const target = goalHost();
    const client = { ...target.client, jobsGoalChoices: async () => {
      try { return await target.client.jobsGoalChoices(); }
      catch (failure) { failures.push(failure); throw failure; }
    } };
    view = await mount({ client });
    await new Promise((resolve) => realSetTimeout(resolve, 60));
    await view.hook.settle();
    events = target.uiEvents();
    picker = target.sent.filter((env) => env.schema_version === SchemaJobsGoalChoices);
  } finally {
    globalThis.setTimeout = realSetTimeout;
  }
  assert.equal(picker.length, 1, 'the page sent its own picker request');
  assert.deepEqual(deadlines, [30_000], "the client's own 30-second deadline is the one that fired");
  assert.equal(failures.length, 1);
  assert.equal(failures[0].code, 'reply-timeout');
  assert.equal(failures[0].message, NO_REPLY);
  assert.equal(failures[0].schema_version, SchemaJobsGoalChoices, "the timeout names the request's own schema");
  assert.equal(failures[0].delivery, 'uncertain');
  assert.equal(view.status().props.role, 'alert');
  assert.equal(textOf(view.status()), `Active goals could not be read. ${NO_REPLY}`);
  assert.deepEqual(events, [{ level: 'warn', event: 'jobs.goal_choices_failed', surface: 'jobs', cause: NO_REPLY, fields: { job_id: 'run-1' } }]);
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
