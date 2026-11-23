// After a reconnect the UI goes to ready as soon as the host answers HostReady; the view and request readbacks run behind it.
//   cd frontend && node --experimental-transform-types --test "tests/reconnect-ready-at-once.test.mjs"
// reconnectController.ts has only type imports, so Node loads it directly (the ReconnectFailure class needs transform-types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createReconnectController } from '../src/bridge/reconnectController.ts';

function harness(overrides = {}) {
  const calls = [];
  const gate = {};
  const hold = (name) => new Promise((resolve, reject) => { gate[name] = { resolve, reject }; });
  const connection = (epoch) => ({
    epoch, install() {}, status: () => ({ epoch, phase: 'open' }), subscribeStatus: () => () => {},
    ready: async () => ({ epoch, hostIncarnation: 'host-1' }), close() {},
  });
  const controller = createReconnectController({ client: {}, connect: async (attempt) => connection(attempt.epoch),
    refreshViews: async () => { calls.push('refreshViews'); await hold('views'); },
    reconcileRequests: async () => { calls.push('reconcileRequests'); await hold('requests'); }, ...overrides });
  return { controller, calls, gate };
}
const tick = () => new Promise((resolve) => setTimeout(resolve, 5));

test('ready is published while the views are still being read', async () => {
  const { controller, calls, gate } = harness();
  controller.start(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  assert.deepEqual(calls, ['refreshViews']);
  gate.views.resolve(); await tick();
  assert.deepEqual(calls, ['refreshViews', 'reconcileRequests']);
  assert.equal(controller.snapshot().phase, 'ready');
  gate.requests.resolve(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  controller.stop();
});

test('a request readback that fails is logged and the connection stays up', async () => {
  const { controller, gate } = harness();
  controller.start(); await tick();
  gate.views.resolve(); await tick();
  gate.requests.reject(new Error('read failed')); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  controller.stop();
});

test('a view read that fails drops to offline and retries', async () => {
  const { controller, gate } = harness();
  controller.start(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  gate.views.reject(new Error('views failed')); await tick();
  assert.equal(controller.snapshot().phase, 'offline');
  controller.stop();
});
