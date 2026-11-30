import assert from 'node:assert/strict';
import test from 'node:test';
import { sameUsageSummaryProjection } from '../src/shell/usageSummaryProjection.ts';

const reply = (tokens, asOf, liveAsOf) => ({ as_of: asOf, totals: { attempts: 2, input_tokens: tokens },
  live: { as_of: liveAsOf, scope: 'current_host', active_sessions: 1 }, context_window: null });

test('usage read timestamps do not count as visible changes, but a changed summary does', () => {
  assert.equal(sameUsageSummaryProjection(reply(100, '10:00', '10:00'), reply(100, '10:01', '10:01')), true);
  assert.equal(sameUsageSummaryProjection(reply(100, '10:00', '10:00'), reply(100, '10:01', '10:01'), true), false,
    'the open dashboard displays the refreshed as_of timestamp');
  assert.equal(sameUsageSummaryProjection(reply(100, '10:00', '10:00'), reply(101, '10:01', '10:01')), false);
});
