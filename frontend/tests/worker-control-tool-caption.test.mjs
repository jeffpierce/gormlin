import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultFacts.ts', import.meta.url)), formats: ['es'], fileName: 'tool-result-facts' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output)
  .find((item) => item.type === 'chunk' && item.isEntry);
const { describeToolResult } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const describe = (action, reply) => describeToolResult('worker_control',
  JSON.stringify({ action, operation_id: 'operation-1' }), JSON.stringify(reply)).text;

test('worker control transcript cards preserve facts for compact and retained replies', () => {
  const cards = [
    ['stop',
      { action: 'stop', command: { action: 'stop', state: 'stopping', result: { issued: true, terminal_observed: true } } },
      { action: 'stop', command: { action: 'stop', state: 'stopping', issued: true, terminal_observed: true } }],
    ['steer',
      { action: 'steer', command: { action: 'steer', state: 'issued', result: { request_handed_off: true } } },
      { action: 'steer', command: { action: 'steer', state: 'issued', steer_delivery: { mode: 'queued_boundary', handed_off: true } } }],
    ['detach',
      { action: 'detach', command: { action: 'detach', state: 'detached', result: { detach: {} } } },
      { action: 'detach', command: { action: 'detach', state: 'detached', detach_observed: true } }],
    ['query',
      { action: 'query', inspection: { requested_operation_id: 'operation-1', state: 'completed', live: false, reason: 'retained_result' } },
      { action: 'query', inspection: { requested_operation_id: 'operation-1', state: 'completed', live: false, reason: 'retained_result', outcome: 'completed', result_available: true }, target: undefined }],
  ];
  for (const [action, retained, compact] of cards) {
    assert.equal(describe(action, compact), describe(action, retained), action);
  }
  assert.equal(describe('stop', cards[0][2]), 'Worker stopped; terminal state observed');
  assert.equal(describe('steer', cards[1][2]), 'Instruction handed to the worker');
  assert.equal(describe('detach', cards[2][2]), 'Wait detached from the worker');
  const localStop = { state: 'stopping', local_cancellation_requested: true };
  assert.equal(describe('stop', { action: 'stop', command: { action: 'stop', state: 'stopping', result: localStop } }),
    describe('stop', { action: 'stop', command: { action: 'stop', state: 'stopping', ...localStop } }));
  assert.equal(describe('steer', { action: 'steer', command: { action: 'steer', state: 'issued', result: { request_handed_off: true } } }),
    describe('steer', { action: 'steer', command: { action: 'steer', state: 'issued', request_handed_off: true } }));
});

test('successful detach keeps the plain caption in both reply shapes', () => {
  const retained = { action: 'detach', command: { action: 'detach', state: 'detached', result: { detach: {
    action: { receipt: { replay_identity_uncertainties: ['prior_target_identity_unknown'] } },
  } } } };
  const compact = { action: 'detach', command: { action: 'detach', state: 'detached', detach_observed: true,
    detach_observation: { replay_identity_uncertainties: ['prior_target_identity_unknown'] } } };
  const retainedCaption = describe('detach', retained);
  const compactCaption = describe('detach', compact);
  assert.equal(compactCaption, retainedCaption);
  assert.equal(compactCaption, 'Wait detached from the worker');
  assert.doesNotMatch(compactCaption, /Earlier control history/);
});
