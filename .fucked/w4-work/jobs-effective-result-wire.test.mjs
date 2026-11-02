import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/dagRequests.ts', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { dagRequests } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const child = { conversation_id: 'child', standing_agent_id: 'worker', head_id: 'head', generation: 0 };
const source = { kind: 'provider_result', operation_id: 'operation', receipt_id: 'source-receipt' };
const result = (id) => ({ result_id: id, receipt_id: `${id}-receipt`, outcome: 'completed', sequence: 1, source });
const attempt = (id) => ({ attempt_id: id, ordinal: 1, state: 'completed', work_origin_id: `${id}-origin`, child,
  child_receipt_id: 'child-receipt', config_revision: 1, operation_id: 'operation', results: [result(`${id}-result`)],
  dependencies: [], cancel_requested: false, created_at: '2026-10-18T12:00:00Z' });
const task = { task_id: 'task', spec: { key: 'one', title: 'One', standing_agent_id: 'worker', instructions: 'Return actual output', depends_on: [] },
  state: 'completed', current_attempt_id: 'current', attempts: [attempt('historical'), attempt('current')] };
const binding = Object.fromEntries(['model_binding_id', 'account_id', 'route_instance_id', 'route_type_id', 'vendor_model_id',
  'execution_mode', 'credential_reference_id', 'credential_source_id', 'billing_lane_id'].map((key) => [key, '']));
const read = (value) => dagRequests(async (_kind, _schema, _payload, replies) => ({ schema_version: replies[0],
  generated_at: '2026-10-18T12:00:00Z', holds: [], holds_has_more: false, revision: 1, runs: [], has_more: false,
  run: { run_id: 'run', sequence: 1, title: 'Actual run', state: 'completed', revision: 1, parent: child,
    created_at: '2026-10-18T12:00:00Z', definition_digest: 'digest', parent_binding: binding, tasks: [value], logs: [], logs_pruned_through: 0 },
})).queryDAG({});

test('effective result wire is optional for old hosts and must name a retained current-attempt result', async () => {
  assert.equal((await read(task)).run.tasks[0].effective_result_id, undefined);
  const decoded = (await read({ ...task, effective_result_id: 'current-result' })).run.tasks[0];
  assert.equal(decoded.effective_result_id, 'current-result');
  assert.equal(decoded.attempts[1].results[0].source.operation_id, 'operation');
  await assert.rejects(() => read({ ...task, effective_result_id: 'historical-result' }), /not retained by the current attempt/);
  await assert.rejects(() => read({ ...task, effective_result_id: 'missing-result' }), /not retained by the current attempt/);
  await assert.rejects(() => read({ ...task, current_attempt_id: undefined, effective_result_id: 'current-result' }), /not retained by the current attempt/);
});
