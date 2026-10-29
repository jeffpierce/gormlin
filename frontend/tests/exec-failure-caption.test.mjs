import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// The exec result witnessed on four-homes-13 for a command stopped by its 30 s
// deadline: it has an outcome and a reason code but no message.
const deadline = { job_id: 'dfecff0458422f658477cf1313fe8b6f', job_attempt_id: '5304a9e5e58773b3d7b2518a0d292e43',
  status: 'terminal', job_state: 'terminal', waiter_state: 'terminal', outcome: 'cancelled',
  reason_code: 'cancel_requested_group_stopped', runtime: 'pwsh', stdout: '', stderr: '', exit_code: 1 };
const call = { kind: 'live-tool-call', toolCallId: 'toolu_exec_deadline', name: 'exec',
  arguments: { command: 'Start-Sleep -Seconds 120; echo slept' }, status: 'error', result: JSON.stringify(deadline) };

test('a failed exec result without a message is captioned by its outcome and reason, not raw JSON', () => {
  const summary = toolResultPresentation(call).summary;
  assert.equal(summary, 'Ran command · failed: cancelled: cancel requested group stopped');
  assert.doesNotMatch(summary, /job_id|\{/);
});

test('a failed exec launch shows its carried cause', () => {
  const launch = { ...deadline, outcome: 'failed', reason_code: 'process_not_created', exit_code: null, error: 'create_process: Access is denied.' };
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify(launch) }).summary, 'Ran command · failed: create_process: Access is denied.');
});
