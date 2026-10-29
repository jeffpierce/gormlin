import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/composerBusy.ts', import.meta.url)), formats: ['es'], fileName: 'busy' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { hasComposerBusy } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const controller = (over) => ({ inbox: [], operations: [], messages: [], liveOperations: [], ...over });
const row = (state, over) => ({ item_id: 'i-1', state, ...over });
const none = new Set();

test('idle conversation is not busy', () => {
  assert.equal(hasComposerBusy(controller({}), false, none), false);
});
test('(a) a submission in flight is busy', () => {
  assert.equal(hasComposerBusy(controller({}), true, none), true);
});
test('(b) a pending or preparing inbox item is busy', () => {
  assert.equal(hasComposerBusy(controller({ inbox: [row('pending')] }), false, none), true);
  assert.equal(hasComposerBusy(controller({ inbox: [row('preparing')] }), false, none), true);
});
test('(c) a delivered item is busy until its operation is observed, then stops', () => {
  const inbox = [row('delivered', { operation_id: 'op-1' })];
  const awaiting = new Set(['op-1']);
  assert.equal(hasComposerBusy(controller({ inbox }), false, awaiting), true);
  const seen = [{ requestId: 'r', operationId: 'op-1', label: '', state: 'completed' }];
  assert.equal(hasComposerBusy(controller({ inbox, operations: seen }), false, awaiting), false);
  assert.equal(hasComposerBusy(controller({ inbox, messages: [{ chronology: { operationId: 'op-1' } }] }), false, awaiting), false);
  // Historical delivered items never seen going delivered this session are not busy.
  assert.equal(hasComposerBusy(controller({ inbox }), false, none), false);
});
