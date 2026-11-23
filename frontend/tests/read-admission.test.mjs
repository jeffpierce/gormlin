import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const bundle = async (rel, name) => {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(rel, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((i) => i.type === 'chunk' && i.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
};
const { createReadAdmission, MAX_INFLIGHT_PER_LANE } = await bundle('../src/bridge/readAdmission.ts', 'readAdmission');
const { createReadAdmissionDiagnostics, SLOW_WAIT_MS } = await bundle('../src/bridge/readAdmissionDiagnostics.ts', 'diag');
const tick = () => new Promise((resolve) => setImmediate(resolve));
const failure = (code, schema, correlation_id, message) => ({ code, schema_version: schema, correlation_id, message });
const lane = (extra = {}) => {
  const events = []; const started = []; let up = true;
  const admission = createReadAdmission({ failure, available: () => up, onEvent: (e) => events.push(e), ...extra });
  const read = (id, extraEntry = {}) => admission.submit({ schema: 's', correlation_id: id, deadline: Date.now() + 5000,
    dispatch: () => new Promise((resolve) => started.push({ id, resolve })), ...extraEntry });
  return { admission, events, started, read, down: () => { up = false; } };
};

test('reads below the bound are dispatched in the caller\'s turn, with no wait', () => {
  const l = lane();
  for (let i = 0; i < MAX_INFLIGHT_PER_LANE; i += 1) void l.read(`r${i}`);
  assert.equal(l.started.length, MAX_INFLIGHT_PER_LANE);
  assert.ok(l.events.filter((e) => e.reason === 'started').every((e) => e.wait_ms < SLOW_WAIT_MS));
});

test('the read past the bound waits for a slot in arrival order; hydrate jumps only its own lane', async () => {
  const l = lane();
  for (let i = 0; i < MAX_INFLIGHT_PER_LANE; i += 1) void l.read(`r${i}`);
  void l.read('late'); void l.read('hydrate', { front: true });
  assert.equal(l.started.length, MAX_INFLIGHT_PER_LANE);
  l.started[0].resolve(1); await tick();
  assert.equal(l.started.at(-1).id, 'hydrate');
  l.started[1].resolve(1); await tick();
  assert.equal(l.started.at(-1).id, 'late');
});

test('a read past its deadline while waiting is refused as a timeout, never dispatched', async () => {
  const l = lane();
  for (let i = 0; i < MAX_INFLIGHT_PER_LANE; i += 1) void l.read(`r${i}`);
  await assert.rejects(l.read('late', { deadline: Date.now() + 30 }), (e) => e.code === 'reply-timeout');
  assert.equal(l.started.length, MAX_INFLIGHT_PER_LANE);
});

test('waiting reads are refused as no-host when the host goes away', async () => {
  const l = lane();
  for (let i = 0; i < MAX_INFLIGHT_PER_LANE; i += 1) void l.read(`r${i}`);
  const late = l.read('late'); l.down(); l.admission.wake();
  await assert.rejects(late, (e) => e.code === 'no-host');
});

test('no event or refusal code mentions a gate, parking or queue-full', async () => {
  const l = lane();
  for (let i = 0; i < MAX_INFLIGHT_PER_LANE + 3; i += 1) void l.read(`r${i}`).catch(() => undefined);
  await tick();
  assert.ok(l.events.every((e) => ['started', 'expired', 'unavailable', 'completed'].includes(e.reason)));
});

test('diagnostics: one INFO event per slow wait with lane, schema, waited_ms and cause; fast reads post nothing', () => {
  const reports = [];
  const observe = createReadAdmissionDiagnostics((e) => reports.push(e), () => 'host');
  const ev = (wait_ms, reason = 'started') => ({ schema: 'gormlin.conversation.model_choice.v1', correlation_id: 'c', reason, inflight: 24, waiting: 3, max_inflight: 24, age_ms: wait_ms, wait_ms });
  observe('background', ev(10)); observe('background', ev(SLOW_WAIT_MS));
  assert.equal(reports.length, 0);
  observe('foreground', ev(SLOW_WAIT_MS + 1));
  assert.equal(reports.length, 1);
  assert.equal(reports[0].event, 'bridge.read_admission.waited');
  assert.equal(reports[0].level, 'info');
  assert.equal(reports[0].cause, 'lane_full');
  assert.equal(reports[0].fields.lane, 'foreground');
  assert.equal(reports[0].fields.waited_ms, SLOW_WAIT_MS + 1);
  assert.equal(reports[0].fields.schema, 'gormlin.conversation.model_choice.v1');
});
