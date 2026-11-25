import assert from 'node:assert/strict';
import test from 'node:test';
import { elapsedBetween, formatClock, formatDuration, spokenDuration } from './transcriptTiming.ts';

test('durations read compactly and the live counter shows whole seconds', () => {
  assert.equal(formatDuration(850), '850ms');
  assert.equal(formatDuration(3200), '3.2s');
  assert.equal(formatDuration(72_000), '1m 12s');
  assert.equal(formatDuration(3_720_000), '1h 02m');
  assert.equal(formatDuration(3200, true), '3s');
  assert.equal(formatDuration(0, true), '0s');
  assert.equal(formatDuration(undefined), '');
});

test('a span is only measured between two real instants, in order', () => {
  assert.equal(elapsedBetween('2026-11-22T10:00:00Z', '2026-11-22T10:00:02.500Z'), 2500);
  assert.equal(elapsedBetween('2026-11-22T10:00:02Z', '2026-11-22T10:00:00Z'), undefined);
  assert.equal(elapsedBetween('', '2026-11-22T10:00:00Z'), undefined);
});

test('spoken durations use words', () => {
  assert.equal(spokenDuration(3200), '3.2 seconds');
  assert.equal(spokenDuration(72_000), '1 minute 12 seconds');
  assert.equal(spokenDuration(3_720_000), '1 hour 2 minutes');
});

test('a row from another day says which day; today stays a bare clock', () => {
  const now = new Date(2026, 10, 24, 15, 0, 0);
  const at = (y, m, d, h, min) => new Date(y, m, d, h, min, 0).toISOString();
  const bare = formatClock(at(2026, 10, 24, 14, 3), false, now.getTime());
  assert.ok(!/[A-Za-z]{3,}/.test(bare.replace(/[AP]M/i, '')), `today shows no day: ${bare}`);
  const monday = formatClock(at(2026, 10, 23, 14, 3), false, now.getTime());
  assert.ok(monday.endsWith(bare.slice(-5)) && monday.length > bare.length, `yesterday leads with a weekday: ${monday}`);
  const older = formatClock(at(2026, 10, 10, 14, 3), false, now.getTime());
  assert.ok(/10/.test(older) && older.length > monday.length - 3, `an older day leads with its date: ${older}`);
  const lastYear = formatClock(at(2025, 11, 30, 14, 3), false, now.getTime());
  assert.ok(lastYear.includes('2025'), `another year shows the year: ${lastYear}`);
  assert.equal(formatClock('', false, now.getTime()), '');
});