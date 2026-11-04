import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/control-plane/DAGJobsUsageReader.ts', import.meta.url)), formats: ['es'], fileName: 'jobs-usage-reader' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createJobsUsageReader, jobsUsageCoverageState } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const flush = () => new Promise((resolve) => setImmediate(resolve));
const scope = { conversationId: '2c5bdb13318d7accdcbff3951adf9251', since: '2026-10-18T10:39:01.6592108Z',
  lifecycle: '598869bfe29a95e151c92680b6cc1a35:335d1c8eba4659fba38a8ed82ae4c129:running', active: true };
function reply(attempts = 0, pending = 0, tokens = null) {
  return { as_of: '2026-10-18T10:39:56.038901Z', totals: { attempts, complete_attempts: attempts - pending, partial_attempts: 0,
    unobserved_attempts: pending, token_coverage: { input_gap_attempts: 0, output_gap_attempts: 0, pending_attempts: pending },
    counters: { input_tokens: tokens === null ? null : tokens === 0 ? 0 : 12970, output_tokens: tokens === null ? null : tokens === 0 ? 0 : 942, total_tokens: tokens } },
    attempts: attempts ? [{ attribution: { attempt_id: '15dd338ca745b5721c42ab16b08ff7b0', operation_id: '335d1c8eba4659fba38a8ed82ae4c129' },
      finished_at: pending ? null : '2026-10-18T10:39:56.038901Z' }] : [], buckets: [] };
}
function harness() {
  let now = Date.parse('2026-10-18T10:39:40.326Z');
  const listeners = new Set(); const requests = []; const readings = [];
  const timing = { now: () => new Date(now).toISOString(), changed(callback) { listeners.add(callback); return () => listeners.delete(callback); } };
  const reader = createJobsUsageReader({ usageSummary(query) { return new Promise((resolve, reject) => requests.push({ query, resolve, reject })); } }, (reading) => readings.push(reading), timing);
  // advance() moves the clock and delivers one host "usage moved" push to the reader.
  return { reader, requests, readings, listeners, latest: () => readings.at(-1),
    async advance(ms) { now += ms; for (const listener of [...listeners]) listener(); await flush(); } };
}

test('selected running Jobs attempt refreshes to settled usage without a task reselect and without overlapping reads', async () => {
  const h = harness(); h.reader.update(scope);
  assert.deepEqual(h.requests[0].query, { filter: { conversation_id: scope.conversationId }, window_start: scope.since,
    window_end: '2026-10-18T10:39:40.326Z', limit: 25 });
  h.requests[0].resolve(reply()); await flush();
  assert.equal(jobsUsageCoverageState(h.latest()), 'no-data');
  await h.advance(5000); assert.equal(h.requests.length, 2);
  h.reader.update({ ...scope, active: false, lifecycle: scope.lifecycle.replace('running', 'completed:ffe13cd66745641b93cf9784ed2aeec9') });
  assert.equal(h.requests.length, 2, 'terminal invalidation waits behind the outstanding active read');
  await h.advance(16000);
  h.requests[1].resolve(reply()); await flush();
  assert.equal(h.requests.length, 3);
  assert.equal(h.requests[2].query.window_start, scope.since);
  assert.equal(h.requests[2].query.window_end, '2026-10-18T10:40:01.326Z');
  const settled = reply(1, 0, 13912); h.requests[2].resolve(settled); await flush();
  assert.equal(h.latest().reply, settled, 'canonical counters and source identities are retained verbatim');
  assert.equal(h.latest().reply.totals.counters.total_tokens, 13912);
  assert.equal(jobsUsageCoverageState(h.latest()), 'applied');
  await h.advance(5000); assert.equal(h.requests.length, 3, 'a settled attempt reads nothing more when usage moves');
  h.reader.dispose();
});

test('terminal follow-through catches late usage when the host reports it, then stops reading', async () => {
  const h = harness(); h.reader.update({ ...scope, active: false, lifecycle: 'completed' });
  h.requests[0].resolve(reply()); await flush();
  assert.equal(h.requests.length, 1, 'nothing is read on a timer while no usage moves');
  assert.equal(jobsUsageCoverageState(h.latest()), 'no-data');
  await h.advance(5000); assert.equal(h.requests.length, 2, 'usage moving reads an unsettled finished attempt again');
  h.reader.dispose();
  const late = harness(); late.reader.update({ ...scope, active: false, lifecycle: 'completed' });
  late.requests[0].resolve(reply(1, 1)); await flush(); await late.advance(5000);
  late.requests[1].resolve(reply(1, 0, 0)); await flush();
  assert.equal(jobsUsageCoverageState(late.latest()), 'applied', 'an actual complete zero-token attempt remains complete');
  await late.advance(5000); assert.equal(late.requests.length, 2); late.reader.dispose();
});

test('attempt switches drop superseded replies, keep requests serial, and disposal cancels queued work', async () => {
  const h = harness(); h.reader.update(scope);
  const next = { ...scope, conversationId: 'other-child', since: '2026-10-18T10:40:00Z', lifecycle: 'new-attempt:running' };
  h.reader.update(next); assert.equal(h.requests.length, 1); assert.equal(h.latest().reply, null);
  h.requests[0].resolve(reply(1, 0, 13912)); await flush();
  assert.equal(h.requests.length, 2); assert.equal(h.latest().reply, null);
  assert.equal(h.requests[1].query.filter.conversation_id, next.conversationId);
  h.reader.update({ ...next, lifecycle: 'new-attempt:completed', active: false });
  h.reader.dispose(); const count = h.readings.length;
  h.requests[1].resolve(reply(1, 0, 0)); await flush(); await h.advance(30000);
  assert.equal(h.requests.length, 2); assert.equal(h.readings.length, count); assert.equal(h.listeners.size, 0);
});

test('a refresh failure retains the last canonical observation with stale coverage', async () => {
  const h = harness(); h.reader.update(scope);
  const known = reply(1, 0, 13912); h.requests[0].resolve(known); await flush(); await h.advance(5000);
  h.requests[1].reject(new Error('Usage query unavailable')); await flush();
  assert.equal(h.latest().reply, known); assert.equal(h.latest().reply.as_of, known.as_of);
  assert.equal(h.latest().error, 'Usage query unavailable'); assert.equal(jobsUsageCoverageState(h.latest()), 'stale');
  await h.advance(5000); assert.equal(jobsUsageCoverageState(h.latest()), 'stale', 'last-good data stays stale until a successful refresh');
  h.reader.dispose(); assert.equal(h.listeners.size, 0);
});
