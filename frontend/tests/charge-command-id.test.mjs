import assert from 'node:assert/strict';
import { mock, test } from 'node:test';
import { build } from 'vite';
import { fileURLToPath } from 'node:url';

async function load(path, fileName) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const [{ chargeCommandID, chargeRequestOutstanding, submitCharge }, { createHostClient }] = await Promise.all([
  load('../src/usage/chargeCommandID.ts', 'charge-command-id'), load('../src/bridge/client.ts', 'bridge-client'),
]);

let seed = 0;
const charge = () => ({ account_id: 'acct', vendor_id: 'VENDOR-OPENAI', period_start: '2026-11-01T00:00:00.000Z',
  period_end: '2026-12-01T00:00:00.000Z', amount: String(20 + ++seed), currency: 'USD', evidence_source: 'receipt' });
const ids = (...names) => { const queue = [...names]; return () => queue.shift() ?? 'unexpected-new-command'; };

// A host whose reply to the charge command is a gormlin.bridge.error.v1 payload,
// delivered through the production HostClient so the rejection has its real shape.
function clientReplying(payload) {
  const listeners = new Set(); const connection = new Set();
  const transport = {
    send(env) {
      // No payload: the connection drops after the send, the real lost-reply case.
      if (!payload) queueMicrotask(() => connection.forEach((listener) => listener({ epoch: 1, phase: 'closed', cause: 'The host connection closed.' })));
      if (payload) queueMicrotask(() => listeners.forEach((listener) => listener({
        kind: 'reply', schema_version: 'gormlin.bridge.error.v1', correlation_id: env.correlation_id, payload })));
      return { ok: true };
    },
    subscribe(listener) { listeners.add(listener); return () => listeners.delete(listener); },
    subscribeConnection(listener) { connection.add(listener); return () => connection.delete(listener); },
    state() { return { state: 'host', post() {} }; },
  };
  const client = createHostClient({ transport, timeoutMs: 40 });
  return (input) => (id) => client.recordSubscriptionCharge({ ...input, command_id: id });
}

for (const [name, message] of [
  ['a lock refusal', 'Not saved: the usage log is in use by another program. Retrying is safe.'],
  ['a non-lock refusal', 'Not saved: access denied. Retrying is safe.'],
]) {
  test(`${name} shows the host sentence and clears the pending command ID`, async () => {
    const input = charge();
    const record = clientReplying({ code: 'ERR-ROUTE-UNAVAILABLE', message, cause_detail: 'charge_not_saved' });
    const { outcome } = submitCharge(input, ids('first'), record(input));
    assert.deepEqual(await outcome, { kind: 'not_saved', message });
    assert.equal(chargeCommandID(input, ids('second')).id, 'second');
  });
}

test('an uncertain refusal shows the host sentence and keeps the pending command ID', async () => {
  const input = charge();
  const message = 'Could not confirm saved: access denied. Retrying is safe.';
  const record = clientReplying({ code: 'ERR-ROUTE-UNAVAILABLE', message, cause_detail: 'charge_uncertain' });
  assert.deepEqual(await submitCharge(input, ids('first'), record(input)).outcome, { kind: 'uncertain', message });
  assert.equal(chargeCommandID(input, ids('unexpected')).id, 'first');
});

test('the typed field decides, not the sentence', async () => {
  const input = charge();
  // Text that says Not saved, without the typed cause_detail, must not clear the ID.
  const record = clientReplying({ code: 'ERR-ROUTE-UNAVAILABLE', message: 'Not saved: something' });
  const result = await submitCharge(input, ids('first'), record(input)).outcome;
  assert.equal(result.kind, 'uncertain');
  assert.match(result.message, /^Not saved: something /);
  assert.equal(chargeCommandID(input, ids('unexpected')).id, 'first');
});

test('a connection that drops after the send is uncertain, names the bridge cause, and keeps the ID', async () => {
  const input = charge();
  const result = await submitCharge(input, ids('first'), clientReplying(null)(input)).outcome;
  assert.equal(result.kind, 'uncertain');
  assert.match(result.message, /The host connection closed\./);
  assert.match(result.message, /retrying is safe/);
  assert.equal(chargeCommandID(input, ids('unexpected')).id, 'first');
});

test('a request the bridge reports unsent is definite and clears the ID', async () => {
  const input = charge();
  const rejected = { code: 'no-host', message: 'The native Gormlin host is unavailable.', delivery: 'unsent' };
  const result = await submitCharge(input, ids('first'), () => Promise.reject(rejected)).outcome;
  assert.deepEqual(result, { kind: 'not_saved', message: rejected.message });
  assert.equal(chargeCommandID(input, ids('second')).id, 'second');
});

test('a reopened dialog joins the request in flight and the ID lives until the definite outcome', async () => {
  const input = charge();
  let calls = 0; let settle;
  const record = () => { calls += 1; return new Promise((_, reject) => { settle = reject; }); };
  const first = submitCharge(input, ids('first'), record);
  // The dialog is closed and reopened here; its component state is gone.
  const reopened = submitCharge(structuredClone(input), ids('unexpected-new-command'), record);
  assert.equal(first.joined, false);
  assert.equal(reopened.joined, true);
  assert.equal(calls, 1, 'a second concurrent request was sent for the same charge');
  assert.equal(chargeRequestOutstanding(input), true);
  assert.equal(chargeCommandID(input, ids('unexpected')).id, 'first');
  // The reply is lost: uncertain for both, and the next retry still carries the ID.
  settle({ code: 'reply-timeout', message: 'No correlated host reply arrived before the deadline.' });
  const [a, b] = await Promise.all([first.outcome, reopened.outcome]);
  assert.equal(a.kind, 'uncertain'); assert.deepEqual(a, b);
  assert.equal(chargeRequestOutstanding(input), false);
  const retry = submitCharge(input, ids('unexpected'), (id) => { assert.equal(id, 'first'); return Promise.resolve({}); });
  assert.deepEqual(await retry.outcome, { kind: 'saved' });
  assert.equal(chargeCommandID(input, ids('after-saved')).id, 'after-saved');
});

test('a definite refusal while a joined dialog waits clears the ID for both', async () => {
  const input = charge();
  let settle;
  const first = submitCharge(input, ids('first'), () => new Promise((_, reject) => { settle = reject; }));
  const reopened = submitCharge(input, ids('unexpected'), () => assert.fail('second request'));
  settle({ code: 'ERR-ROUTE-UNAVAILABLE', message: 'Not saved: x. Retrying is safe.', cause_detail: 'charge_not_saved' });
  assert.deepEqual(await first.outcome, await reopened.outcome);
  assert.equal(chargeCommandID(input, ids('fresh')).id, 'fresh');
});

// A transport whose host never answers, then goes away: the first attempt times
// out locally (uncertain), the retry is refused before sending (unsent).
function clientTimingOutThenGone() {
  let host = true; const sent = [];
  const transport = {
    send(env) { sent.push(env.payload.command_id); return { ok: true }; },
    subscribe() { return () => {}; }, subscribeConnection() { return () => {}; },
    state() { return host ? { state: 'host', post() {} } : { state: 'no-host', reason: 'The native Gormlin host is unavailable.' }; },
  };
  const client = createHostClient({ transport, timeoutMs: 20 });
  return { sent, goAway: () => { host = false; },
    record: (input) => (id) => client.recordSubscriptionCharge({ ...input, command_id: id }) };
}

test('an unsent retry after a timed-out attempt keeps the original command ID', async () => {
  const input = charge();
  const { sent, goAway, record } = clientTimingOutThenGone();
  // subscriptionClient gives the charge a 15 s reply deadline; fake timers expire it.
  mock.timers.enable({ apis: ['setTimeout'] });
  let first;
  try {
    const pending = submitCharge(input, ids('first'), record(input)).outcome;
    mock.timers.tick(15_000);
    first = await pending;
  } finally { mock.timers.reset(); }
  assert.equal(first.kind, 'uncertain');
  assert.match(first.message, /No correlated host reply arrived before the deadline\./);
  goAway();
  const retry = await submitCharge(input, ids('unexpected-new-command'), record(input)).outcome;
  assert.equal(retry.kind, 'uncertain');
  assert.match(retry.message, /The native Gormlin host is unavailable\./);
  assert.match(retry.message, /earlier attempt/);
  assert.deepEqual(sent, ['first'], 'the unsent retry must not have reached the transport');
  assert.equal(chargeCommandID(input, ids('unexpected-new-command')).id, 'first');
  // A host refusal that says charge_not_saved for the same ID is definite and releases it.
  const definite = await submitCharge(input, ids('unexpected-new-command'), () => Promise.reject({ code: 'ERR-ROUTE-UNAVAILABLE',
    message: 'Not saved: x. Retrying is safe.', cause_detail: 'charge_not_saved' })).outcome;
  assert.equal(definite.kind, 'not_saved');
  assert.equal(chargeCommandID(input, ids('fresh')).id, 'fresh');
});

test('an unsent first attempt, with nothing earlier unresolved, releases the ID', async () => {
  const input = charge();
  const { sent, goAway, record } = clientTimingOutThenGone();
  goAway();
  const result = await submitCharge(input, ids('first'), record(input)).outcome;
  assert.deepEqual(result, { kind: 'not_saved', message: 'The native Gormlin host is unavailable.' });
  assert.deepEqual(sent, []);
  assert.equal(chargeCommandID(input, ids('second')).id, 'second');
});
