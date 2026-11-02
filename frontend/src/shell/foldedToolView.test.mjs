import assert from 'node:assert/strict';
import test from 'node:test';
import { unfoldToolView } from './foldedToolView.ts';

test('a folded call reads as the operation it is', () => {
  assert.deepEqual(unfoldToolView('dag', { action: 'task_hold', question: 'q' }), { name: 'dag_hold', rawArguments: { question: 'q' } });
  assert.deepEqual(unfoldToolView('jobs', '{"action":"worker_query","operation_id":"o"}'), { name: 'worker_control', rawArguments: { action: 'query', operation_id: 'o' } });
  assert.deepEqual(unfoldToolView('introspect', { action: 'list_models' }), { name: 'provider_models', rawArguments: { action: 'list' } });
  assert.deepEqual(unfoldToolView('spawn_agent', { input: 'x' }), { name: 'subagent', rawArguments: { input: 'x', action: 'spawn' } });
  assert.equal(unfoldToolView('browser', { action: 'webmcp_call' }).name, 'webmcp');
});

test('an unfolded call is returned as it came', () => {
  const args = { action: 'status', job_id: 'j' };
  assert.deepEqual(unfoldToolView('jobs', args), { name: 'jobs', rawArguments: args });
  assert.deepEqual(unfoldToolView('fs', { action: 'read' }), { name: 'fs', rawArguments: { action: 'read' } });
});
