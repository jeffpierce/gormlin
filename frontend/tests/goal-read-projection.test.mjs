import assert from 'node:assert/strict';
import test from 'node:test';
import { sameGoalProjection } from '../src/shell/goalProjection.ts';

test('unchanged goal reads preserve their projection and changed goal data remains visible', () => {
  const goal = { goal_id: 'goal-1', revision: 3, updated_at: '10:00', state: 'active',
    spec: { objective: 'ship the feature', steps: [{ text: 'wire the UI', status: 'pending' }] }, runs: [] };
  assert.equal(sameGoalProjection(goal, { ...goal, updated_at: '10:01', accounting: { observed_at: '10:01' } }), true);
  assert.equal(sameGoalProjection(goal, { ...goal, state: 'paused' }), false);
  assert.equal(sameGoalProjection(null, null), true);
});
