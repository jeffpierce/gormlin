import assert from 'node:assert/strict';
import test from 'node:test';
import { adminErrorText } from './adminErrorText.ts';

test('plain bridge failures retain both typed code and host message', () => {
  assert.equal(adminErrorText({ code: 'ERR-CONFIG-CONFLICT', message: 'Settings changed.' }, 'fallback'),
    'ERR-CONFIG-CONFLICT: Settings changed.');
});

test('existing errors, code-only failures, and unknown failures keep useful output', () => {
  assert.equal(adminErrorText(new Error('Read failed.'), 'fallback'), 'Read failed.');
  assert.equal(adminErrorText({ code: 'ERR-CONFIG-CONFLICT', message: 'ERR-CONFIG-CONFLICT: stale' }, 'fallback'),
    'ERR-CONFIG-CONFLICT: stale');
  assert.equal(adminErrorText({ code: 'ERR-CONFIG-CONFLICT' }, 'fallback'), 'ERR-CONFIG-CONFLICT');
  assert.equal(adminErrorText({ detail: 'untyped' }, 'surface fallback'), 'surface fallback');
});
