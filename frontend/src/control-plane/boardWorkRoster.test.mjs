import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./boardWork.ts', import.meta.url)), formats: ['es'], fileName: 'boardwork' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { canStopChild, childStopNotice, isActiveRoster, rosterRow } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);

const row = (state, extra = {}) => ({ work_origin_id: 'origin', state, title: 'worker', standing_agent_id: 'agent', conversation_id: 'c', created_at: '2026-11-15T10:00:00Z', ...extra });

test('a child admitted in this run and not started yet is active and can be stopped', { timeout: 30000 }, () => {
  assert.equal(isActiveRoster(row('admitted')), true);
  assert.equal(canStopChild(row('admitted')), true);
});

test('a child that ended is never active and offers no Stop, whatever its state word', { timeout: 30000 }, () => {
  for (const state of ['admitted', 'running', 'cancelling', 'completed']) {
    const ended = row(state, { finished_at: '2026-11-15T10:05:00Z', operation_id: 'op' });
    assert.equal(isActiveRoster(ended), false, state);
    assert.equal(canStopChild(ended), false, state);
    const board = rosterRow(ended);
    assert.equal(board.live, false, state);
    assert.equal(board.stop.kind, 'none', state);
  }
});

test('a completed child of an earlier run is a recent row with no Stop', { timeout: 30000 }, () => {
  const board = rosterRow(row('completed', { finished_at: '2026-11-15T10:05:00Z', upstream: { run_id: 'run' } }));
  assert.equal(board.live, false);
  assert.equal(board.stop.kind, 'none');
  assert.equal(board.stop.reason, 'This worker is not running.');
});

test('Stop on a child that had already finished says so in a plain sentence', { timeout: 30000 }, () => {
  assert.equal(childStopNotice({ disposition: 'already_finished' }), 'This agent had already finished.');
  assert.equal(childStopNotice({ disposition: 'stopped' }), '');
  assert.match(childStopNotice({ disposition: 'cancel_requested', cancel_outcome: 'not_found' }), /no longer active/);
});
