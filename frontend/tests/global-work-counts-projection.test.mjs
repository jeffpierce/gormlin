import assert from 'node:assert/strict';
import test from 'node:test';
import { sameGlobalWorkCounts } from '../src/shell/globalWorkCountsProjection.ts';

test('global-work read timestamps do not create state when visible counts are unchanged', () => {
  const first = { as_of: '10:00', scope: 'host-active-work', completeness: 'active-only', operations: [], total: 0 };
  const timestampOnly = { ...first, as_of: '10:01' };
  assert.equal(sameGlobalWorkCounts(first, timestampOnly), true);
  assert.equal(sameGlobalWorkCounts(first, { ...timestampOnly, total: 1 }), false);
});
