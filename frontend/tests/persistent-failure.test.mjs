// A read failure that clears by itself is not a WARN; the same cause that keeps happening is one.
//   cd frontend && node --test "tests/persistent-failure.test.mjs"
// persistentFailure.ts has only type imports, so Node's strip-only mode loads it directly.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createPersistentFailureProbe } from '../src/diagnostic/persistentFailure.ts';

function probe(options = {}) {
  const reports = [];
  let clock = 0;
  const created = createPersistentFailureProbe({ event: 'read.failed', surface: 'shell',
    report: (event) => reports.push(event), now: () => clock, ...options });
  return { probe: created, reports, advance: (ms) => { clock += ms; } };
}

test('a transient failure that clears reports nothing at any level', () => {
  const { probe: p, reports } = probe();
  p.fail('ERR-PROTOCOL-UNQUALIFIED');
  p.fail('ERR-PROTOCOL-UNQUALIFIED');
  p.ok();
  assert.deepEqual(reports, []);
});

test('three consecutive failures of one cause are exactly one warn', () => {
  const { probe: p, reports } = probe({ fields: { effect: 'last figures kept' } });
  assert.equal(p.fail('ERR-ORPHAN-HELD'), false);
  assert.equal(p.fail('ERR-ORPHAN-HELD'), false);
  assert.equal(p.fail('ERR-ORPHAN-HELD'), true);
  assert.equal(reports.length, 1);
  const [event] = reports;
  assert.equal(event.level, 'warn');
  assert.equal(event.event, 'read.failed');
  assert.equal(event.surface, 'shell');
  assert.equal(event.cause, 'ERR-ORPHAN-HELD');
  assert.equal(event.fields.effect, 'last figures kept');
  assert.equal(event.fields.attempts, 3);
  assert.equal(event.fields.for_ms, 0);
});

test('a long streak keeps its one warn', () => {
  const { probe: p, reports } = probe();
  for (let attempt = 0; attempt < 12; attempt += 1) p.fail('host-refused');
  assert.equal(reports.length, 1);
  assert.equal(reports[0].fields.attempts, 3);
});

test('30 seconds with fewer than three failures is one warn, with its duration', () => {
  const { probe: p, reports, advance } = probe();
  p.fail('host-refused');
  advance(31_000);
  p.fail('host-refused');
  assert.equal(reports.length, 1);
  assert.equal(reports[0].fields.attempts, 2);
  assert.equal(reports[0].fields.for_ms, 31_000);
  advance(31_000);
  p.fail('host-refused');
  assert.equal(reports.length, 1, 'the same continuing streak stays quiet');
});

test('a success resets the streak; the next run reports again', () => {
  const { probe: p, reports } = probe();
  p.fail('host-refused'); p.fail('host-refused'); p.fail('host-refused');
  assert.equal(p.ok(), true, 'the ended streak had warned');
  p.fail('host-refused'); p.fail('host-refused');
  assert.equal(reports.length, 1);
  assert.equal(p.fail('host-refused'), true);
  assert.equal(reports.length, 2);
});

test('a different cause starts its own streak instead of continuing the last', () => {
  const { probe: p, reports } = probe();
  p.fail('cause-a'); p.fail('cause-a');
  p.fail('cause-b');
  assert.deepEqual(reports, []);
  p.fail('cause-b'); p.fail('cause-b');
  assert.equal(reports.length, 1);
  assert.equal(reports[0].cause, 'cause-b');
});

test('detail identifies the streak and reaches the record', () => {
  const { probe: p, reports } = probe();
  p.fail('route_inventory_unavailable', { route_scope: 'a' });
  p.fail('route_inventory_unavailable', { route_scope: 'b' });
  p.fail('route_inventory_unavailable', { route_scope: 'c' });
  assert.deepEqual(reports, []);
  p.fail('route_inventory_unavailable', { route_scope: 'c' });
  p.fail('route_inventory_unavailable', { route_scope: 'c' });
  assert.equal(reports.length, 1);
  assert.equal(reports[0].fields.route_scope, 'c');
});
