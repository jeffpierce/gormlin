import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/dagMutationState.ts', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { classifyDAGMutationFailure, readRetainedDAGMutation, setRetainedDAGMutation, subscribeRetainedDAGMutation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('unconfirmed and unanswered creates are sent again; only a definite refusal settles', () => {
  assert.equal(classifyDAGMutationFailure({ code: 'ERR-DAG-CREATE-UNCONFIRMED', message: 'Run original-id could not be confirmed.' }), 'retry');
  assert.equal(classifyDAGMutationFailure({ code: 'timeout' }), 'retry');
  assert.equal(classifyDAGMutationFailure(null), 'retry');
  assert.equal(classifyDAGMutationFailure({ code: 'ERR-DAG-INVALID' }), 'settled');
});

test('an unconfirmed create survives a panel subscriber leaving and returning', () => {
  const request = { contextKey: 'scope', kind: 'create', payload: { command_id: 'original' } };
  let first = 0;
  const unsubscribe = subscribeRetainedDAGMutation(() => { first++; });
  setRetainedDAGMutation(request);
  unsubscribe();
  setRetainedDAGMutation({ ...request });
  let second = 0;
  const stop = subscribeRetainedDAGMutation(() => { second++; });
  assert.equal(readRetainedDAGMutation().payload.command_id, 'original');
  assert.equal(first, 1);
  setRetainedDAGMutation(null);
  assert.equal(second, 1);
  stop();
});
