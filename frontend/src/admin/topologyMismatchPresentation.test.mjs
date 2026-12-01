import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const panel = readFileSync(new URL('./AdminRuntimePanels.tsx', import.meta.url), 'utf8');
const handler = readFileSync(new URL('../../../internal/providerhost/admin.go', import.meta.url), 'utf8');

test('a host revision mismatch is logged without the stale glyph mapping', () => {
  assert.doesNotMatch(panel, /revision_mismatch[^\n]*stateFor\('stale'\)/);
  assert.match(handler, /topology_runtime_revision_mismatch/);
  assert.match(handler, /provider topology runtime revision differs/);
});
