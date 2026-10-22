import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import ts from 'typescript';

const source = await readFile(new URL('./rulingInboxObservation.ts', import.meta.url), 'utf8');
const js = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const url = `data:text/javascript;base64,${Buffer.from(js).toString('base64')}`;
const { isCompleteGlobalRulingEmpty } = await import(url);
const observation = (overrides = {}) => ({ observedHolds: [], count: 0, observed: true, pageBound: false, loading: false, stale: false, error: null, ...overrides });

test('an empty selected run cannot hide a principal-wide hold observed on another run', () => {
  const otherRunHold = { run_id: 'run-b', task_id: 'task-b', attempt_id: 'attempt-b', hold_id: 'hold-b', generation: 4 };
  assert.equal(isCompleteGlobalRulingEmpty(observation({ observedHolds: [otherRunHold], count: 1 })), false);
});

test('only a current, complete, observed global empty page qualifies for hiding', () => {
  assert.equal(isCompleteGlobalRulingEmpty(observation()), true);
  assert.equal(isCompleteGlobalRulingEmpty(observation({ observed: false })), false);
  assert.equal(isCompleteGlobalRulingEmpty(observation({ stale: true })), false);
  assert.equal(isCompleteGlobalRulingEmpty(observation({ pageBound: true })), false);
  assert.equal(isCompleteGlobalRulingEmpty(observation({ loading: true })), false);
  assert.equal(isCompleteGlobalRulingEmpty(observation({ error: 'offline' })), false);
});
