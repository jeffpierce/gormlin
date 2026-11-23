import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/goalTagHold.tsx', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { findGoalTagHold, finishGoalTag, goalTagCapacity, readGoalTagHolds, reserveGoalTag, subscribeGoalTagHolds, renderHeldGoalTag } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('a tag in flight is held by exact client/principal/job scope and released when it ends, however it ends', () => {
  const client = { lastReady: () => ({ endpoint: { principal_id: 'principal', host_id: 'host' } }) };
  const other = { lastReady: client.lastReady };
  let changes = 0;
  const unsubscribe = subscribeGoalTagHolds(client, () => { changes++; });
  const hold = reserveGoalTag(client, 'principal', 'host', 'run-1', 'goal-1');
  assert.ok(hold);
  assert.equal(reserveGoalTag(client, 'principal', 'host', 'run-1', 'goal-2'), null);
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'principal', 'host', 'run-1').goalId, 'goal-1');
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'other-principal', 'host', 'run-1'), undefined);
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'principal', 'other-host', 'run-1'), undefined);
  assert.equal(findGoalTagHold(readGoalTagHolds(other), 'principal', 'host', 'run-1'), undefined);
  assert.match(renderHeldGoalTag(client), /<button[^>]*disabled[^>]*>Add to goal/);
  // A failed tag, whatever its code, releases the hold: the next tag is simply tried.
  finishGoalTag(client, hold);
  unsubscribe();
  assert.equal(changes, 2);
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'principal', 'host', 'run-1'), undefined);
  assert.ok(reserveGoalTag(client, 'principal', 'host', 'run-1', 'goal-1'));
});
test('capacity refuses before sending and never evicts an unresolved hold', () => {
  const client = {};
  const holds = [];
  for (let i = 0; i < goalTagCapacity; i++) holds.push(reserveGoalTag(client, 'p', 'h', `job-${i}`, 'goal'));
  assert.ok(holds.every(Boolean));
  assert.equal(reserveGoalTag(client, 'p', 'h', 'one-more', 'goal'), null);
  assert.ok(findGoalTagHold(readGoalTagHolds(client), 'p', 'h', 'job-0'));
  finishGoalTag(client, holds[0]);
  assert.ok(reserveGoalTag(client, 'p', 'h', 'one-more', 'goal'));
});
