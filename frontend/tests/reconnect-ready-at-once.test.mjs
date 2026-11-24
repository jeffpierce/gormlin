// After a reconnect the UI goes to ready as soon as the host answers HostReady; required view reads run behind it.
//   cd frontend && node --experimental-transform-types --test "tests/reconnect-ready-at-once.test.mjs"
// reconnectController.ts has only type imports, so Node loads it directly (the ReconnectFailure class needs transform-types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createReconnectController } from '../src/bridge/reconnectController.ts';

function harness() {
  const calls = [];
  const gate = {};
  const hold = (name) => new Promise((resolve, reject) => { gate[name] = { resolve, reject }; });
  const connection = (epoch) => ({
    epoch, install() {}, status: () => ({ epoch, phase: 'open' }), subscribeStatus: () => () => {},
    ready: async () => ({ epoch, hostIncarnation: 'host-1' }), close() {},
  });
  const controller = createReconnectController({ client: {}, connect: async (attempt) => connection(attempt.epoch),
    refreshViews: async () => { calls.push('refreshViews'); await hold('views'); } });
  return { controller, calls, gate };
}
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));

test('ready is published while the views are still being read', async () => {
  const { controller, calls, gate } = harness();
  controller.start(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  assert.deepEqual(calls, ['refreshViews']);
  gate.views.resolve(); await tick();
  assert.deepEqual(calls, ['refreshViews']);
  assert.equal(controller.snapshot().phase, 'ready');
  controller.stop();
});

test('a required view failure from a retired epoch leaves the current connection ready', async () => {
  const { controller, gate } = harness();
  controller.start(); await tick();
  const retired = gate.views;
  controller.stop(); controller.start(); await tick();
  const current = controller.snapshot();
  assert.equal(current.phase, 'ready');
  retired.reject(new Error('old view read failed')); await tick();
  assert.equal(controller.snapshot(), current);
  gate.views.resolve(); await tick();
  controller.stop();
});

test('a current required view failure drops to offline with retry', async () => {
  const { controller, gate } = harness();
  controller.start(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  gate.views.reject(new Error('views failed')); await tick();
  assert.equal(controller.snapshot().phase, 'offline');
  assert.equal(controller.snapshot().action, 'retry');
  controller.stop();
});
