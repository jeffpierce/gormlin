import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// The host honors memory_embedding_timeout values of 1 through
// seam.MaxPalaceEmbeddingTimeoutSeconds (internal/seam/palace_embedding_timeout.go):
// the whole seconds a time.Duration can represent. That ceiling bounds what
// Gormlin can represent, not how long the operator may wait, so Admin, the page
// copy and the manual must all name it and say which it is.
const panel = readFileSync(new URL('./GeneralPanel.tsx', import.meta.url), 'utf8');
const copy = readFileSync(new URL('./embeddingTimeout.ts', import.meta.url), 'utf8');
const constants = readFileSync(new URL('../bridge/palaceConstants.ts', import.meta.url), 'utf8');
const manual = readFileSync(new URL('../../../docs/manual/admin-general.md', import.meta.url), 'utf8');

test('the page mirrors the host\'s largest representable timeout', () => {
  assert.match(constants, /export const PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS = 9_223_372_036;/);
});

test('Admin embedding timeout guidance names the range and why it ends', () => {
  const field = panel.match(/\{ label: 'Embedding timeout \(s\)'[^}]*\}/);
  assert.ok(field, 'embedding timeout field not found in GeneralPanel.tsx');
  assert.match(field[0], /detail: EMBEDDING_TIMEOUT_DETAIL/);
  assert.match(copy, /from 1 to \$\{PALACE_EMBEDDING_MAX_TIMEOUT_SECONDS\.toLocaleString\('en-US'\)\} inclusive/);
  assert.match(copy, /not a cap Gormlin chose/);
  assert.match(copy, /only time limit/);
  assert.match(copy, /Stop or cancel still ends the work sooner/);
  assert.doesNotMatch(copy, /\b600\b|up to \d|capped/i);
});

test('manual embedding timeout row names the same range and limit', () => {
  const row = manual.split('\n').find((line) => line.startsWith('| Embedding timeout (s) |'));
  assert.ok(row, 'embedding timeout row not found in admin-general.md');
  assert.match(row, /from 1 to 9,223,372,036 inclusive/);
  assert.match(row, /not a cap Gormlin chose/);
  assert.match(row, /only deadline/);
  assert.match(row, /Stop or cancel still ends the work sooner/);
  assert.doesNotMatch(row, /\b600\b|capped/i);
});
