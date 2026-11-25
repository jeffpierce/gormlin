import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/stateTopic.ts', import.meta.url)), formats: ['es'], fileName: 's' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { subscribeStateTopic } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

function fixture() {
  const listeners = new Set(); const reported = []; const seen = [];
  const client = { subscribeEvents: (fn) => { listeners.add(fn); return () => listeners.delete(fn); },
    uiEvent: (event) => { reported.push(event); return Promise.resolve({}); } };
  const push = (topic, scope, sequence) => listeners.forEach((fn) => fn({ schema_version: 'gormlin.state.changed.v1',
    correlation_id: 'c', payload: { topic, scope, revision: 0, sequence } }));
  subscribeStateTopic(client, 'conversation.frames', (scope, reason) => seen.push([scope, reason]));
  return { push, seen, reported };
}

test('every push for the topic triggers one read, other topics and schemas are ignored', () => {
  const { push, seen } = fixture();
  push('conversation.frames', 'a', 1); push('conversation.frames', 'a', 2); push('conversation.inbox', 'a', 1);
  assert.deepEqual(seen, [['a', 'push'], ['a', 'push']]);
});

test('a skipped or restarted sequence is one logged gap and one resync read', () => {
  const { push, seen, reported } = fixture();
  push('conversation.frames', 'a', 1); push('conversation.frames', 'a', 4); push('conversation.frames', 'a', 1);
  assert.deepEqual(seen.map((item) => item[1]), ['push', 'gap', 'gap']);
  assert.equal(reported.length, 2);
  assert.deepEqual(reported[0].fields, { topic: 'conversation.frames', scope: 'a', expected: 2, got: 4 });
  assert.equal(reported[0].event, 'state.push.gap');
});

test('sequences are tracked per scope', () => {
  const { push, seen, reported } = fixture();
  push('conversation.frames', 'a', 1); push('conversation.frames', 'b', 1); push('conversation.frames', 'a', 2);
  assert.equal(reported.length, 0);
  assert.equal(seen.length, 3);
});

test('a new endpoint is a new publisher: its sequences start over without a gap report', () => {
  const listeners = new Set(); const ready = new Set(); const reported = []; const seen = [];
  const client = { subscribeEvents: (fn) => { listeners.add(fn); return () => listeners.delete(fn); },
    subscribeHostReady: (fn) => { ready.add(fn); return () => ready.delete(fn); },
    uiEvent: (event) => { reported.push(event); return Promise.resolve({}); } };
  const push = (sequence) => listeners.forEach((fn) => fn({ schema_version: 'gormlin.state.changed.v1', correlation_id: 'c',
    payload: { topic: 'conversation.frames', scope: 'a', revision: 0, sequence } }));
  const hostReady = (endpoint) => ready.forEach((fn) => fn({ endpoint: { endpoint_id: endpoint } }));
  subscribeStateTopic(client, 'conversation.frames', (scope, reason) => seen.push(reason));
  hostReady('e1'); push(1); push(2); push(3);
  hostReady('e1'); push(4); // the full-host upgrade of the same endpoint keeps counting
  hostReady('e2'); push(1); push(2);
  assert.deepEqual(seen, ['push', 'push', 'push', 'push', 'push', 'push']);
  assert.equal(reported.length, 0);
  push(5);
  assert.equal(reported.length, 1, 'a real skip on the same endpoint is still a gap');
});
