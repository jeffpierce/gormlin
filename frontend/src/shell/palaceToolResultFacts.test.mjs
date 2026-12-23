import assert from 'node:assert/strict';
import test from 'node:test';
import { describePalaceResult } from './palaceToolResultFacts.ts';

test('save shows one line of subject before the memory number and database', () => {
  const save = (subject) => describePalaceResult('memory', 'save', JSON.stringify({
    database: 'notes', receipt: { memory: { id: 42, subject } },
  }));
  assert.equal(save(' First\nsecond '), 'Saved memory First second #42 · notes');
  assert.equal(save(' '), 'Saved memory #42 · notes');
  assert.ok(save('a'.repeat(500)).endsWith('… #42 · notes'));
});
