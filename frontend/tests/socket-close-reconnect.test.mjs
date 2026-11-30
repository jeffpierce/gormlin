// A host 1001 "going away" close is a transient transport end: the page
// reconnects with the usual backoff instead of waiting for the operator.
//   cd frontend && node --test "tests/socket-close-reconnect.test.mjs"
// socketClose.ts has no imports and reconnectController.ts has only type
// imports, so Node's strip-only mode loads both directly.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { classifySocketClose, closeFailureKind, socketDropFields } from '../src/bridge/socketClose.ts';
import { createReconnectController, ReconnectFailure } from '../src/bridge/reconnectController.ts';

const tick = () => new Promise((resolve) => setTimeout(resolve, 5));

// A connection that stays open until the test closes it with a close code.
function harness() {
  const connects = [];
  let closed = null;
  const controller = createReconnectController({
    client: {},
    connect: async (attempt) => {
      connects.push(attempt.epoch);
      const epoch = attempt.epoch;
      return {
        epoch,
        install() {},
        status: () => ({ epoch, phase: 'open' }),
        subscribeStatus: (fn) => { closed = fn; return () => { closed = null; }; },
        ready: async () => ({ epoch, hostIncarnation: 'host-1' }),
        close() {},
      };
    },
    refreshViews: async () => {},
  });
  // The page's socket closed with the given code: the channel publishes the
  // typed close and the bootstrap turns it into the controller's failure kind.
  const closeWith = (code) => {
    const close = classifySocketClose(code);
    closed({ epoch: connects.length, phase: 'closed',
      failure: new ReconnectFailure(closeFailureKind(close), `socket closed by peer (code ${code})`) });
  };
  return { controller, connects, closeWith };
}

test('every close code the LAN host sends is classified on purpose', () => {
  // The host closes every server-side page-channel teardown with 1001
  // (internal/lanui/page_channel_pumps.go:62), and uses 1002, 1009 and 1013
  // for a protocol error, a message over the limit and a full output queue
  // (page_channel_pumps.go:64-69).
  assert.equal(classifySocketClose(1001).kind, 'transient');
  assert.equal(classifySocketClose(1001).retryable, true);
  assert.equal(classifySocketClose(1002).kind, 'protocol');
  assert.equal(classifySocketClose(1002).retryable, false);
  assert.equal(classifySocketClose(1009).kind, 'oversize');
  assert.equal(classifySocketClose(1009).retryable, false);
  assert.equal(classifySocketClose(1013).kind, 'transient');
  assert.equal(classifySocketClose(1013).retryable, true);
  // The browser's own codes: a dropped connection retries, a deliberate or
  // unrecognized end does not.
  assert.equal(classifySocketClose(1006).retryable, true);
  assert.equal(classifySocketClose(1012).retryable, true);
  assert.equal(classifySocketClose(1000).kind, 'normal');
  assert.equal(classifySocketClose(1000).retryable, false);
  assert.equal(classifySocketClose(4321).kind, 'unknown');
  assert.equal(classifySocketClose(4321).retryable, false);
  assert.equal(closeFailureKind(classifySocketClose(1001)), 'transient');
  assert.equal(closeFailureKind(classifySocketClose(1002)), 'protocol');
  assert.equal(closeFailureKind(classifySocketClose(1009)), 'oversize');
  assert.equal(closeFailureKind(classifySocketClose(1000)), 'unknown');
  assert.equal(closeFailureKind(undefined), 'unknown');
});

test('a 1001 close schedules the usual reconnect', async () => {
  const { controller, connects, closeWith } = harness();
  controller.start();
  await tick();
  assert.equal(connects.length, 1);
  closeWith(1001);
  await tick();
  const offline = controller.snapshot();
  assert.equal(offline.phase, 'offline');
  assert.equal(offline.action, 'none');
  assert.ok(offline.retryInMs >= 500, `a reconnect is scheduled, got ${offline.retryInMs}`);
  await new Promise((resolve) => setTimeout(resolve, offline.retryInMs + 150));
  assert.equal(connects.length, 2, 'the page reconnected after the host went away');
  controller.stop();
});

test('a final close waits for the operator instead of looping', async () => {
  const { controller, connects, closeWith } = harness();
  controller.start();
  await tick();
  closeWith(1002);
  await tick();
  const offline = controller.snapshot();
  assert.equal(offline.phase, 'offline');
  assert.equal(offline.action, 'retry');
  assert.equal(offline.retryInMs, undefined);
  await new Promise((resolve) => setTimeout(resolve, 700));
  assert.equal(connects.length, 1, 'a protocol close does not reconnect on its own');
  controller.stop();
});

test('one drop report carries the close code, socket age, last inbound gap and epoch', () => {
  const fields = socketDropFields({
    epoch: 7, code: 1001, kind: 'transient', cause: 'socket closed by peer (code 1001)',
    socket_age_ms: 1211, ms_since_last_inbound: 42, dropped_at: '2026-11-29T20:07:57.180Z',
  });
  assert.deepEqual(fields, {
    epoch: 7, code: 1001, kind: 'transient', socket_age_ms: 1211,
    ms_since_last_inbound: 42, dropped_at: '2026-11-29T20:07:57.180Z',
  });
});
