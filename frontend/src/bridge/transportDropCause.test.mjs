import assert from 'node:assert/strict';
import test from 'node:test';
import { transportDropCause } from './transportDropCause.ts';

// A dropped socket rejects every pending read with this one typed cause; the reconnect
// controller already records it once, so a read that sees it must stay quiet.
test('a read rejected by a transport drop is recognised by its typed code', () => {
  assert.equal(transportDropCause({ code: 'disconnected', message: 'socket transport error' }), 'socket transport error');
  assert.equal(transportDropCause({ code: 'disconnected', message: '' }), 'The host connection dropped.');
});

test('a host refusal, a malformed reply and a missing host are not drops', () => {
  assert.equal(transportDropCause({ code: 'ERR-PROTOCOL-UNQUALIFIED', message: 'This message is no longer queued.' }), null);
  assert.equal(transportDropCause({ code: 'ERR-ORPHAN-HELD', message: 'The exact retained request is unavailable.' }), null);
  assert.equal(transportDropCause({ code: 'malformed-reply', message: 'The correlated host reply was malformed.' }), null);
  assert.equal(transportDropCause({ code: 'no-host', message: 'The native Gormlin host is unavailable.' }), null);
});

test('a superseded read, a plain error or a bare string is not a drop', () => {
  assert.equal(transportDropCause(new Error('Read owner disposed or superseded.')), null);
  assert.equal(transportDropCause('socket transport error'), null);
  assert.equal(transportDropCause(null), null);
  assert.equal(transportDropCause(undefined), null);
});
