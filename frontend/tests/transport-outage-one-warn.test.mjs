// A transport outage is one record, not one per closed reconnect attempt; HostReady ends it.
//   cd frontend && node --test "tests/transport-outage-one-warn.test.mjs"
// reconnectController.ts and transportOutage.ts have only type imports, so Node's strip-only
// loader runs them directly.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createReconnectController, ReconnectFailure } from '../src/bridge/reconnectController.ts';
import { reportTransportOutage } from '../src/bridge/transportOutage.ts';

const tick = () => new Promise((resolve) => setTimeout(resolve, 5));
const transportError = () => new ReconnectFailure('transient', 'socket transport error');
const closed = (epoch) => ({ epoch, phase: 'closed', failure: transportError() });

function harness() {
  const attempts = [];
  const events = [];
  const controller = createReconnectController({
    client: {},
    onTransportClosed: (_epoch, failure, firstOfOutage) =>
      reportTransportOutage(failure.message, firstOfOutage, (event) => events.push(event)),
    // A connection that opens and then closes before HostReady, as the bootstrap's does when the
    // host drops it; succeed() is the one connection that reaches HostReady.
    connect: async (attempt) => {
      const listeners = new Set();
      let status = { epoch: attempt.epoch, phase: 'open' };
      let settle = { resolve() {}, reject() {} };
      const ready = new Promise((resolve, reject) => {
        settle = { resolve, reject };
      });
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
  return { controller, attempts, events };
}

// A deliberate retry after a drop takes the same begin() path as an automatic one.
async function retry(controller, attempts) {
  controller.stop(); controller.start(); await tick();
  return attempts.at(-1);
}

test('many closed reconnect attempts of one outage are one record', async () => {
  const { controller, attempts, events } = harness();
  controller.start(); await tick();
  attempts[0].emit(closed(attempts[0].epoch)); await tick();
  assert.equal(events.length, 1, 'the first drop is the outage record');
  const [event] = events;
  assert.equal(event.level, 'warn');
  assert.equal(event.event, 'bridge.transport.closed');
  assert.equal(event.surface, 'shell');
  assert.equal(event.cause, 'socket transport error');
  assert.equal(event.fields.epoch, undefined, 'the epoch must not make each attempt its own record');
  assert.equal(event.fields.effect, 'reads and pushes wait for the new connection');

  for (let attempt = 2; attempt <= 5; attempt += 1) {
    const record = await retry(controller, attempts);
    record.emit(closed(record.epoch)); await tick();
    assert.equal(events.length, 1, `close ${attempt} of the same outage stays quiet`);
  }
  controller.stop();
});

test('a connection that reaches HostReady ends the outage; a later drop is a new record', async () => {
  const { controller, attempts, events } = harness();
  controller.start(); await tick();
  attempts[0].emit(closed(attempts[0].epoch)); await tick();
  assert.equal(events.length, 1);

  const connected = await retry(controller, attempts);
  connected.succeed(); await tick();
  assert.equal(controller.snapshot().phase, 'ready');
  connected.emit(closed(connected.epoch)); await tick();
  assert.equal(events.length, 2, 'the next outage after HostReady is its own record');
  assert.equal(events[1].event, 'bridge.transport.closed');
  controller.stop();
});
