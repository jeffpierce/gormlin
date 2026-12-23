import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output)
  .find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
// Canonical Source85 created mutation; title/count come from its retained started call.
const result = { schema_version: 'gormlin.dag.mutation.v1',
  command_id: '75ddaf283f7c349d6d61b8cd3af4e3ebb057f507a35a7f14f1802908c47ed41d',
  receipt_id: '739e86055533cfb4a450358b1715d28c', run_id: '746444af157e4d8b070eceaee43a01dd',
  revision: 11, disposition: 'created' };
const args = { action: 'spec_submit', title: 'JOBS84_CANCEL_RETRY', tasks: [{ key: 'root' }, { key: 'join' }] };
const call = { kind: 'live-tool-call', toolCallId: 'call_jrxc9nju', name: 'dag', arguments: args,
  status: 'done', result: JSON.stringify(result) };

test('created Jobs submission names actual title and retained task count without technical identity', () => {
  const shown = toolResultPresentation(call);
  assert.equal(shown.summary, 'Submitted job · JOBS84_CANCEL_RETRY · 2 tasks');
  assert.equal(shown.stillRunning, false);
  assert.doesNotMatch(shown.summary, /746444|739e860|75ddaf|details are not available|completed|executing/);
  assert.equal(toolResultPresentation({ ...call, arguments: JSON.stringify(args) }).summary, shown.summary);
  assert.equal(call.result, JSON.stringify(result));
});

test('an absent count is not invented', () => {
  assert.equal(toolResultPresentation({ ...call, arguments: { action: 'spec_submit', title: args.title } }).summary,
    'Submitted job · JOBS84_CANCEL_RETRY · Submission recorded');
});

test('running, failed and unqualified responses do not assert successful submission', () => {
  assert.equal(toolResultPresentation({ ...call, status: 'running', result: undefined }).summary,
    'Submit job · JOBS84_CANCEL_RETRY · running');
  assert.equal(toolResultPresentation({ ...call, status: 'error', result: undefined,
    errorMessage: 'ERR-DAG-INVALID: task metadata is incomplete or oversized' }).summary,
    'Submit job · JOBS84_CANCEL_RETRY · failed: task metadata is incomplete or oversized');
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify({ ...result, schema_version: 'other' }) }).summary,
    'Submit job · JOBS84_CANCEL_RETRY · Job submission was not confirmed');
});

test('background exec jobs retain their separate action and result decoding', () => {
  assert.equal(toolResultPresentation({ ...call, name: 'jobs', arguments: { action: 'status' },
    result: JSON.stringify({ job_id: 'background-command', state: 'completed' }) }).summary,
    'Checked a job · Job completed');
});

// Projection of the actual Source91 human-cleanup dag status reply, retained in
// source91-independent-goal-jobs-human-cleanup-readonly.json. Source91's body
// already carried these fields; no effective-result/read-table wire is needed.
const statusResult = { schema_version: 'gormlin.dag.snapshot.v1', revision: 75,
  run: { run_id: 'd66b2807b01b14cf62d668f96fa44abc', title: 'GOAL91_JOBS', state: 'completed', revision: 5,
    progress: { total: 1, completed: 1, active: 0, held: 0, failed: 0, cancelled: 0, pending: 0, interrupted: 0 },
    tasks: [{ task_id: '55a4a4b40851d7e826d0f35b6070c68d', state: 'completed', spec: { key: 'root', title: 'GOAL91 root' } }] },
  runs: [], has_more: false };
const statusCall = { ...call, toolCallId: 'toolu_01DdJ2jQn4P4K6oaxASjtmjB',
  arguments: { action: 'status', run_id: statusResult.run.run_id }, result: JSON.stringify(statusResult) };

test('actual Jobs status names its job, observed run state and task progress in the existing caption', () => {
  const original = statusCall.result;
  assert.equal(toolResultPresentation(statusCall).summary, 'Checked job · GOAL91_JOBS · Completed · 1/1 task');
  assert.equal(toolResultPresentation({ ...statusCall, arguments: JSON.stringify(statusCall.arguments) }).summary,
    'Checked job · GOAL91_JOBS · Completed · 1/1 task');
  assert.doesNotMatch(toolResultPresentation(statusCall).summary, /child work|details are not available|d66b280|55a4a4|schema/);
  assert.equal(statusCall.result, original, 'Full canonical details remain untouched');
});

test('Jobs status preserves live and failure facts without borrowing another job identity', () => {
  assert.equal(toolResultPresentation({ ...statusCall, status: 'running', result: undefined }).summary, 'Check job · running');
  assert.equal(toolResultPresentation({ ...statusCall, status: 'error', result: undefined,
    errorMessage: 'ERR-DAG-INVALID: the selected job is unavailable' }).summary,
    'Check job · failed: the selected job is unavailable');
  const failed = JSON.stringify({ ...statusResult, run: { ...statusResult.run, state: 'failed',
    progress: { ...statusResult.run.progress, completed: 0, failed: 1 } } });
  assert.equal(toolResultPresentation({ ...statusCall, result: failed }).summary, 'Checked job · GOAL91_JOBS · Failed · 0/1 task');
  assert.equal(toolResultPresentation({ ...statusCall, arguments: { action: 'status', run_id: 'another-job' } }).summary,
    'Check job · The requested job was not returned');
});

test('Jobs catalog status counts the returned page and does not invent a selected job', () => {
  assert.equal(toolResultPresentation({ ...statusCall, arguments: { action: 'status' },
    result: JSON.stringify({ ...statusResult, run: null, runs: [statusResult.run], has_more: true }) }).summary,
    'Checked jobs · 1 job returned');
  assert.equal(toolResultPresentation({ ...statusCall, result: JSON.stringify({ ...statusResult, schema_version: 'other' }) }).summary,
    'Check job · Job status was not recognized');
});

test('task_complete reads as finishing the task, and a refused call does not', () => {
  const done = { ...call, name: 'task_complete', arguments: { report: 'Built it.' }, result: JSON.stringify({ completed: true, report_bytes: 9, next: 'End the turn now.' }) };
  assert.match(toolResultPresentation(done).summary, /^Completed the task/);
  assert.match(toolResultPresentation({ ...done, status: 'error', result: undefined, errorMessage: 'task_complete needs a report' }).summary, /^Could not complete the task/);
});
