import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/unparsedReport.ts', import.meta.url)), formats: ['es'], fileName: 'u' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createUnparsedReporter, classifyUnparsed } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const cases = [
  ['orphan reply: known schema, nothing pending', { reason: 'unknown-schema-version', kind: 'reply', pending: false, known: true },
    'bridge.client.orphan_reply', 'no_pending_request', 'reply_ignored', 'info'],
  ['malformed reply: a waiting request whose reply did not parse', { reason: 'missing-payload', kind: 'reply', pending: true, known: true },
    'bridge.client.malformed_reply', 'missing-payload', 'request_failed', 'warn'],
  ['a waiting request answered with an unexpected schema is also a malformed reply', { reason: 'unknown-schema-version', kind: 'reply', pending: true, known: true },
    'bridge.client.malformed_reply', 'unknown-schema-version', 'request_failed', 'warn'],
  ['unknown push: an event for a schema this page never heard of', { reason: 'unknown-schema-version', kind: 'event', pending: false, known: false },
    'bridge.client.unknown_event', 'unknown_schema', 'event_ignored', 'warn'],
  ['bad envelope: not a well-formed message', { reason: 'invalid-kind', kind: 'bogus', pending: false, known: false },
    'bridge.client.bad_envelope', 'invalid-kind', 'message_ignored', 'warn'],
];
for (const [name, seen, event, cause, effect, level] of cases) {
  test(name, () => {
    assert.deepEqual(classifyUnparsed(seen), { event, cause, effect, level });
  });
}

test('each case is one structured record per schema and cause per minute, with a count, no payload', () => {
  const sent = []; let clock = 0;
  const report = createUnparsedReporter((event) => sent.push(event), 60_000, () => clock);
  const orphan = { reason: 'unknown-schema-version', schema_version: 'gormlin.conversation.inbox.list.v1', kind: 'reply', pending: false, known: true };
  for (let i = 0; i < 5; i += 1) report(orphan);
  report({ ...orphan, schema_version: 'gormlin.shell.zoom.v1' });
  assert.equal(sent.length, 2);
  assert.equal(sent[0].event, 'bridge.client.orphan_reply');
  assert.equal(sent[0].level, 'info');
  assert.deepEqual(sent[0].fields, { schema_version: 'gormlin.conversation.inbox.list.v1', kind: 'reply', pending: false, effect: 'reply_ignored', count: 1 });
  clock = 61_000;
  report(orphan);
  assert.equal(sent[2].fields.count, 5, 'the next record carries the 4 suppressed plus this one');
});
