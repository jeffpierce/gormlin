import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/goalTagHold.tsx', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { findGoalTagHold, finishGoalTag, goalTagCapacity, goalTagDefinitelyRefused, readGoalTagHolds, reserveGoalTag, subscribeGoalTagHolds, renderHeldGoalTag } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('unknown tag stays held across subscribers, with exact client/principal/job scope', () => {
  const client = { lastReady: () => ({ endpoint: { principal_id: 'principal', host_id: 'host' } }) };
  const other = { lastReady: client.lastReady };
  let changes = 0;
  const unsubscribe = subscribeGoalTagHolds(client, () => { changes++; });
  const hold = reserveGoalTag(client, 'principal', 'host', 'run-1', 'goal-1');
  assert.ok(hold);
  assert.equal(reserveGoalTag(client, 'principal', 'host', 'run-1', 'goal-2'), null);
  unsubscribe();
  finishGoalTag(client, hold, 'Run run-1 and goal goal-1 are unconfirmed.');
  assert.equal(changes, 1);
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'principal', 'host', 'run-1').goalId, 'goal-1');
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'other-principal', 'host', 'run-1'), undefined);
  assert.equal(findGoalTagHold(readGoalTagHolds(client), 'principal', 'other-host', 'run-1'), undefined);
  assert.equal(findGoalTagHold(readGoalTagHolds(other), 'principal', 'host', 'run-1'), undefined);
  const html = renderHeldGoalTag(client);
  assert.match(html, /<button[^>]*disabled[^>]*>Add to goal/);
  assert.match(html, /role="alert"[^>]*>Run run-1 and goal goal-1 are unconfirmed/);
  assert.doesNotMatch(html, /goal-tag-choice/);
  assert.equal(goalTagDefinitelyRefused({ code: 'ERR-GOAL-TAG-UNCONFIRMED' }), false);
  assert.equal(goalTagDefinitelyRefused({ code: 'timeout' }), false);
  assert.equal(goalTagDefinitelyRefused({ code: 'ERR-JOB-CONFLICT' }), true);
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
