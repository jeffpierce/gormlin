import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/stateTopic.ts', import.meta.url)), formats: ['es'], fileName: 's' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { subscribePushedRead } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const settle = () => new Promise((resolve) => setTimeout(resolve, 30));

function fixture() {
  const listeners = new Set(); const sequences = new Map();
  const client = { subscribeEvents: (fn) => { listeners.add(fn); return () => listeners.delete(fn); }, uiEvent: () => Promise.resolve({}) };
  const push = (topic, scope = '') => { const next = (sequences.get(topic + scope) ?? 0) + 1; sequences.set(topic + scope, next);
    listeners.forEach((fn) => fn({ schema_version: 'gormlin.state.changed.v1', correlation_id: 'c', payload: { topic, scope, revision: 0, sequence: next } })); };
  return { client, push };
}

test('one read on subscribe and one per push, with no timer', async () => {
  const { client, push } = fixture(); let reads = 0;
  const stop = subscribePushedRead(client, 'alerts', async () => { reads += 1; });
  await settle(); assert.equal(reads, 1);
  await settle(); await settle(); assert.equal(reads, 1, 'nothing reads while nothing is pushed');
  push('alerts'); await settle(); assert.equal(reads, 2);
  push('jobs'); await settle(); assert.equal(reads, 2, 'another topic does not read');
  stop(); push('alerts'); await settle(); assert.equal(reads, 2, 'a stopped subscription does not read');
});

test('a push during a read is not lost: exactly one more read follows', async () => {
  const { client, push } = fixture(); let reads = 0; let release;
  const stop = subscribePushedRead(client, 'dag', () => new Promise((resolve) => { reads += 1; release = resolve; }));
  await settle(); push('dag'); push('dag'); push('dag'); await settle(); assert.equal(reads, 1);
  release(); await settle(); assert.equal(reads, 2, 'three pushes during the read became one follow-up read');
  release(); await settle(); stop();
});

test('a scope filter ignores other scopes, and minGapMs coalesces a burst into one trailing read', async () => {
  const { client, push } = fixture(); let reads = 0;
  const stop = subscribePushedRead(client, 'context_status', async () => { reads += 1; }, { scope: 'a', minGapMs: 250 });
  await settle(); assert.equal(reads, 1);
  push('context_status', 'b'); await settle(); assert.equal(reads, 1, 'another scope is ignored');
  for (let i = 0; i < 20; i += 1) push('context_status', 'a');
  await settle(); assert.equal(reads, 1, 'a burst inside the gap waits');
  await new Promise((resolve) => setTimeout(resolve, 300)); assert.equal(reads, 2, 'the burst became one read when the gap ended');
  stop();
});

test('a scoped topic counts only its own scope while a plain topic beside it counts every scope', async () => {
  const { client, push } = fixture(); let reads = 0;
  const stop = subscribePushedRead(client, [{ topic: 'review', scope: 'run-a' }, 'config'], async () => { reads += 1; });
  await settle(); assert.equal(reads, 1);
  push('review', 'run-b'); await settle(); assert.equal(reads, 1, 'another run is ignored');
  push('review', 'run-a'); await settle(); assert.equal(reads, 2, 'this run reads');
  push('config'); await settle(); assert.equal(reads, 3, 'the plain topic reads on its global scope');
  push('config', 'any'); await settle(); assert.equal(reads, 4, 'and on any scope');
  stop(); push('review', 'run-a'); await settle(); assert.equal(reads, 4, 'a stopped subscription does not read');
});
