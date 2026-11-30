// A persistent transport outage is one warning, not one per closed attempt.
//   cd frontend && node --test "tests/transport-outage-one-warn.test.mjs"
// The injected clock and timer make the 30-second threshold deterministic.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createReconnectController, ReconnectFailure } from '../src/bridge/reconnectController.ts';
import { reportTransportOutage } from '../src/bridge/transportOutage.ts';

const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
const transportError = (message = 'socket transport error') => new ReconnectFailure('transient', message);
const closed = (epoch, failure = transportError()) => ({ epoch, phase: 'closed', failure });

function harness({ injectClock = true } = {}) {
  const attempts = [];
  const events = [];
  let clock = 0;
  let outageTimer;
  let armedOutageTimer;
  let retryTimer;
  const controller = createReconnectController({
    client: {},
    ...(injectClock ? { now: () => clock } : {}),
    setOutageTimer: (callback, delay) => { outageTimer = { callback, delay }; armedOutageTimer = outageTimer; return outageTimer; },
    clearOutageTimer: (timer) => { if (outageTimer === timer) outageTimer = undefined; },
    setRetryTimer: (callback, delay) => { retryTimer = { callback, delay }; return retryTimer; },
    clearRetryTimer: (timer) => { if (retryTimer === timer) retryTimer = undefined; },
    onTransportOutage: (cause, count, seconds) =>
      reportTransportOutage(cause, count, seconds, (event) => events.push(event)),
    connect: async (attempt) => {
      const listeners = new Set();
      let status = { epoch: attempt.epoch, phase: 'open' };
      let settle = { resolve() {}, reject() {} };
      const ready = new Promise((resolve, reject) => { settle = { resolve, reject }; });
      const record = { epoch: attempt.epoch,
        succeed() { settle.resolve({ epoch: attempt.epoch, hostIncarnation: 'host-1' }); },
        emit(next) {
          status = next;
          if (next.phase === 'closed') settle.reject(next.failure ?? transportError());
          for (const listener of [...listeners]) listener(next);
        },
        connection: {
          epoch: attempt.epoch, install() {}, status: () => status,
          subscribeStatus(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
          ready: async () => ready,
          close() {},
        } };
      attempts.push(record);
      return record.connection;
    },
    refreshViews: async () => {},
  });
  return { controller, attempts, events, advanceClock(ms) { clock += ms; },
    pendingTimers() { return { outage: outageTimer, retry: retryTimer }; },
    fireStaleOutageTimer() { armedOutageTimer?.callback(); },
    fireOutageTimer() { const timer = outageTimer; outageTimer = undefined; timer?.callback(); },
    async retry() { const timer = retryTimer; retryTimer = undefined; timer?.callback(); await tick(); return attempts.at(-1); } };
}

test('one drop followed by HostReady is below the WARN threshold', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  const reconnected = await h.retry();
  reconnected.succeed(); await tick();
  assert.equal(h.controller.snapshot().phase, 'ready');
  assert.equal(h.events.length, 0);
  h.controller.stop();
});

test('the third consecutive close warns once and later retries stay quiet', async () => {
  const h = harness();
  h.controller.start(); await tick();
  for (let count = 1; count <= 5; count += 1) {
    const attempt = count === 1 ? h.attempts[0] : await h.retry();
    attempt.emit(closed(attempt.epoch, transportError(`close ${count}`))); await tick();
    if (count === 3) {
      assert.equal(h.events.length, 1);
      const [event] = h.events;
      assert.equal(event.level, 'warn');
      assert.equal(event.event, 'bridge.transport.closed');
      assert.equal(event.surface, 'shell');
      assert.equal(event.cause, 'close 3');
      assert.equal(event.fields.closed_attempts, 3);
      assert.equal(event.fields.outage_seconds, 0);
      assert.equal(event.fields.epoch, undefined, 'epoch defeats the outbox repeat window');
      assert.equal(event.fields.effect, 'reads and pushes wait for the new connection');
      assert.equal(event.fields.recovery, 'next successful connection');
    }
  }
  assert.equal(h.events.length, 1, 'five closes remain one warning');
  h.controller.stop();
});

test('one close warns at 30 seconds even when the next attempt does not close', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  assert.equal(h.events.length, 0);
  assert.equal(h.pendingTimers().outage.delay, 30_000);
  h.advanceClock(30_000);
  h.fireOutageTimer();
  assert.equal(h.events.length, 1);
  assert.equal(h.events[0].fields.closed_attempts, 1);
  assert.equal(h.events[0].fields.outage_seconds, 30);
  h.controller.stop();
});

test('late HostReady honors the elapsed deadline while its timer callback is pending', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  const reconnected = await h.retry();
  h.advanceClock(31_000);
  reconnected.succeed(); await tick();
  assert.equal(h.events.length, 1);
  assert.equal(h.events[0].fields.outage_seconds, 31);
  assert.equal(h.pendingTimers().outage, undefined);
  h.controller.stop();
});

test('timer-first then late HostReady still produces exactly one WARN', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  const reconnected = await h.retry();
  h.advanceClock(30_000);
  h.fireOutageTimer();
  assert.equal(h.events.length, 1);
  h.advanceClock(1_000);
  reconnected.succeed(); await tick();
  assert.equal(h.events.length, 1);
  h.controller.stop();
});

test('HostReady immediately before the deadline clears the quiet outage', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  const reconnected = await h.retry();
  h.advanceClock(29_999);
  reconnected.succeed(); await tick();
  assert.equal(h.events.length, 0);
  assert.equal(h.pendingTimers().outage, undefined);
  h.controller.stop();
});

test('HostReady resets the outage so the next drop counts from one', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  let attempt = await h.retry();
  attempt.succeed(); await tick();
  attempt.emit(closed(attempt.epoch)); await tick();
  assert.equal(h.events.length, 0, 'the fresh outage starts at one closed attempt');
  for (let count = 2; count <= 3; count += 1) {
    attempt = await h.retry();
    attempt.emit(closed(attempt.epoch)); await tick();
  }
  assert.equal(h.events.length, 1);
  assert.equal(h.events[0].fields.closed_attempts, 3);
  h.controller.stop();
});

test('stop from the offline subscriber clears timers and fences the close accounting', async () => {
  const h = harness();
  let stopped = false;
  h.controller.subscribe(() => {
    if (!stopped && h.controller.snapshot().phase === 'offline' && h.controller.snapshot().failure) {
      stopped = true;
      h.controller.stop();
    }
  });
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  assert.deepEqual(h.pendingTimers(), { outage: undefined, retry: undefined });
  assert.equal(h.events.length, 0);
});

test('stop and start from offline does not count the old close in the new outage', async () => {
  const h = harness();
  let restarted = false;
  h.controller.subscribe(() => {
    if (!restarted && h.controller.snapshot().phase === 'offline' && h.controller.snapshot().failure) {
      restarted = true;
      h.controller.stop();
      h.controller.start();
    }
  });
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  assert.equal(h.events.length, 0);
  assert.equal(h.pendingTimers().outage, undefined, 'the old close did not seed the restarted outage');

  let attempt = h.attempts.at(-1);
  for (let count = 1; count <= 3; count += 1) {
    attempt.emit(closed(attempt.epoch, transportError(`new outage close ${count}`))); await tick();
    if (count < 3) attempt = await h.retry();
  }
  assert.equal(h.events.length, 1);
  assert.equal(h.events[0].cause, 'new outage close 3');
  assert.equal(h.events[0].fields.closed_attempts, 3);
  h.controller.stop();
});

// Elapsed outage time is monotonic. These run the controller's DEFAULT clock and move
// the two real clocks independently, so a wall-clock step cannot reach the 30 s rule.
test('a +31 s wall-clock step during a 500 ms outage then HostReady is not a WARN', async () => {
  const wallNow = Date.now;
  const h = harness({ injectClock: false });
  try {
    h.controller.start(); await tick();
    h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
    const reconnected = await h.retry();
    Date.now = () => wallNow() + 31_000; // NTP correction / resume from sleep
    reconnected.succeed(); await tick();
    assert.equal(h.controller.snapshot().phase, 'ready');
    assert.equal(h.events.length, 0);
    assert.equal(h.pendingTimers().outage, undefined);
  } finally { Date.now = wallNow; h.controller.stop(); }
});

test('a real 31 s monotonic outage warns exactly once, even if the wall clock stands still', async (t) => {
  const wallNow = Date.now;
  const frozenWall = wallNow();
  const base = performance.now();
  let mono = base;
  t.mock.method(performance, 'now', () => mono);
  const h = harness({ injectClock: false });
  try {
    Date.now = () => frozenWall;
    h.controller.start(); await tick();
    h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
    const reconnected = await h.retry();
    mono += 31_000;
    reconnected.succeed(); await tick();
    assert.equal(h.events.length, 1);
    assert.equal(h.events[0].fields.outage_seconds, 31);
    assert.equal(h.events[0].fields.closed_attempts, 1);
    assert.equal(h.pendingTimers().outage, undefined);
  } finally { Date.now = wallNow; h.controller.stop(); }
});
test('stop with an armed outage timer clears it and a stale callback emits no WARN', async () => {
  const h = harness();
  h.controller.start(); await tick();
  h.attempts[0].emit(closed(h.attempts[0].epoch)); await tick();
  assert.equal(h.pendingTimers().outage?.delay, 30_000, 'the first close armed the 30 s timer');
  h.controller.stop();
  assert.equal(h.pendingTimers().outage, undefined, 'stop cleared the armed timer');
  h.advanceClock(31_000);
  h.fireStaleOutageTimer(); // a callback already queued when stop ran
  assert.equal(h.events.length, 0);
});