import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

// The host honors any positive memory_embedding_timeout (internal/palace
// embedding_config_validate.go), so Admin and the manual must not promise a cap.
const panel = readFileSync(new URL('./GeneralPanel.tsx', import.meta.url), 'utf8');
const manual = readFileSync(new URL('../../../docs/manual/admin-general.md', import.meta.url), 'utf8');

test('Admin embedding timeout text names no cap', () => {
  const field = panel.match(/\{ label: 'Embedding timeout \(s\)'[^}]*\}/);
  assert.ok(field, 'embedding timeout field not found in GeneralPanel.tsx');
  assert.doesNotMatch(field[0], /\b600\b|up to \d|capped/i);
  assert.match(field[0], /does not cap it/);
});

test('manual embedding timeout row names no cap', () => {
  const row = manual.split('\n').find((line) => line.startsWith('| Embedding timeout (s) |'));
  assert.ok(row, 'embedding timeout row not found in admin-general.md');
  assert.doesNotMatch(row, /\b600\b|capped/i);
  assert.match(row, /does not cap it/);
});
