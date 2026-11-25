import assert from 'node:assert/strict';
import test from 'node:test';
import { load } from './tabTestKit.mjs';

const { createRecoveryOwners } = await import(await load('../bridge/recoveryOwners.ts'));

// A timer the test fires by hand, so the grace period is exact.
function rig() {
  const calls = [], logs = [], timers = [];
  const owners = createRecoveryOwners({ start: () => calls.push('start'), stop: () => calls.push('stop') },
    (event, fields) => logs.push({ event, ...fields }),
    (run) => { const timer = { run, cancelled: false }; timers.push(timer); return () => { timer.cancelled = true; }; }, 500);
  const fire = () => { for (const t of timers.splice(0)) if (!t.cancelled) t.run(); };
  return { owners, calls, logs, fire };
}
const run = async () => {};

test('the first-run owner handing over to the shell never stops the socket', () => {
  const { owners, calls, logs, fire } = rig();
  const releaseFirstRun = owners.register('first-run', run);
  releaseFirstRun(); // the first-run page unmounts...
  const releaseShell = owners.register('shell', run); // ...as the shell mounts in the same commit
  fire();
  assert.ok(!calls.includes('stop'), `the connection was stopped: ${calls}`);
  assert.equal(logs.filter((l) => l.event === 'bridge.runtime.stop').length, 0);
  assert.ok(logs.some((l) => l.event === 'bridge.runtime.stop_cancelled' && l.who === 'shell'));
  assert.equal(owners.current(), run);
  releaseShell();
});

test('an old owner released after a newer one registered stops nothing and says so', () => {
  const { owners, calls, logs, fire } = rig();
  const releaseOld = owners.register('old', run);
  const releaseNew = owners.register('new', async () => {});
  releaseOld();
  fire();
  assert.ok(!calls.includes('stop'));
  assert.ok(logs.some((l) => l.event === 'bridge.runtime.owner' && l.who === 'old' && l.stop === 'skipped'));
  assert.notEqual(owners.current(), undefined);
  releaseNew();
});

test('when the last owner leaves and nobody takes over, the connection stops once, with who and why', () => {
  const { owners, calls, logs, fire } = rig();
  const release = owners.register('shell', run);
  release();
  assert.equal(owners.current(), undefined);
  fire();
  assert.deepEqual(calls.filter((c) => c === 'stop'), ['stop']);
  const stop = logs.find((l) => l.event === 'bridge.runtime.stop');
  assert.equal(stop.who, 'shell');
  assert.match(stop.cause, /last owner unmounted/);
  // A later owner restarts the connection the real stop closed.
  owners.register('shell again', run);
  assert.equal(calls.at(-1), 'start');
});

test('a Retry restarts the connection and logs who asked and why before it closes', () => {
  const { owners, calls, logs } = rig();
  owners.register('shell', run);
  calls.length = 0;
  owners.restart('Retry button', 'pressed while the connection was down');
  assert.deepEqual(calls, ['stop', 'start']);
  const line = logs.find((l) => l.event === 'bridge.runtime.restart');
  assert.equal(line.who, 'Retry button');
  assert.match(line.cause, /connection was down/);
  assert.equal(line.owner_id, 1);
  assert.equal(owners.current(), run); // the owner keeps its recovery for the new HostReady
});
