import assert from 'node:assert/strict';
import test from 'node:test';
import { elapsedBetween, formatDuration, spokenDuration } from './transcriptTiming.ts';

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
