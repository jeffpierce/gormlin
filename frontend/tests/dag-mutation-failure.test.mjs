import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/dagMutationState.ts', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { classifyDAGMutationFailure, readRetainedDAGMutation, setRetainedDAGMutation, subscribeRetainedDAGMutation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('unconfirmed and unanswered creates remain held without replay', () => {
  assert.equal(classifyDAGMutationFailure('create', { code: 'ERR-DAG-CREATE-UNCONFIRMED', message: 'Run original-id could not be confirmed.' }), 'hold');
  assert.equal(classifyDAGMutationFailure('create', { code: 'timeout' }), 'hold');
  assert.equal(classifyDAGMutationFailure('create', null), 'hold');
  assert.equal(classifyDAGMutationFailure('create', { code: 'ERR-DAG-INVALID' }), 'settled');
  assert.equal(classifyDAGMutationFailure('control', { code: 'timeout' }), 'retry');
});

test('page-session hold survives a panel subscriber leaving and returning', () => {
  const request = { contextKey: 'scope', kind: 'create', payload: { command_id: 'original' }, held: true };
  let first = 0;
  const unsubscribe = subscribeRetainedDAGMutation(() => { first++; });
  setRetainedDAGMutation(request);
  unsubscribe();
  setRetainedDAGMutation({ ...request, reason: 'Run run-123 could not be confirmed.' });
  let second = 0;
  const stop = subscribeRetainedDAGMutation(() => { second++; });
  assert.equal(readRetainedDAGMutation().payload.command_id, 'original');
  assert.match(readRetainedDAGMutation().reason, /run-123/);
  assert.equal(first, 1);
  setRetainedDAGMutation(null);
  assert.equal(second, 1);
  stop();
});
