// The application's own token entry point and the Goals panel's stylesheet, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import '../../../src/goals/GoalsPanel.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { budgetSummary } from '../../../src/goals/goalBudgetText';
import { GoalsEditor } from '../../../src/goals/GoalsEditor';
import type { GoalView } from '../../../src/bridge/generated/goals.gen';

const at = '2026-11-16T09:16:15Z';
const tokens = { budget_id: 'b-tokens', kind: 'observed_tokens', limit: '10000000', unit: 'tokens' };
const spend = { budget_id: 'b-spend', kind: 'spend', limit: '20', unit: 'USD', basis: 'estimated_api_cost' };
const view = (budgets: readonly unknown[], observations: readonly unknown[]) => ({ spec: { budgets }, budget_observations: observations }) as unknown as GoalView;

/** One budget line of each shape the goal card can show, in the Goals panel's own frame, and the editor's budget row. */
const CASES: readonly (readonly [string, GoalView])[] = [
  ['No budget', view([], [])],
  ['Just created', view([tokens], [])],
  ['Counted in full', view([tokens], [{ budget_id: 'b-tokens', state: 'within_limit', observed_value: '1210207', unit: 'tokens', coverage: 'complete', observed_at: at, cache_read_excluded: '15409725', linked_requests: 97, requests_without_counters: 0 }])],
  ['Requests still running', view([tokens], [{ budget_id: 'b-tokens', state: 'within_limit', observed_value: '150234', unit: 'tokens', coverage: 'partial', observed_at: at, cache_read_excluded: '4449000', linked_requests: 21, requests_without_counters: 6, reason: '6 of 21 linked requests have no usage counters yet; they are counted at a later turn boundary' }])],
  ['One request not counted', view([tokens], [{ budget_id: 'b-tokens', state: 'within_limit', observed_value: '9000', unit: 'tokens', coverage: 'partial', observed_at: at, linked_requests: 2, requests_without_counters: 1 }])],
  ['Used up', view([tokens], [{ budget_id: 'b-tokens', state: 'exhausted', observed_value: '10010207', unit: 'tokens', coverage: 'complete', observed_at: at, cache_read_excluded: '15409725' }])],
  ['Usage unreadable', view([tokens], [{ budget_id: 'b-tokens', state: 'unavailable', unit: 'tokens', coverage: 'unavailable', observed_at: at, reason: 'the usage records could not be read: the file is in use' }])],
  ['Spend', view([spend], [{ budget_id: 'b-spend', state: 'within_limit', observed_value: '12.5', unit: 'USD', coverage: 'complete', observed_at: at }])],
  ['Two budgets', view([tokens, spend], [{ budget_id: 'b-tokens', state: 'within_limit', observed_value: '1210207', unit: 'tokens', coverage: 'complete', observed_at: at, cache_read_excluded: '15409725' }, { budget_id: 'b-spend', state: 'within_limit', observed_value: '1234.5', unit: 'USD', coverage: 'partial', observed_at: at }])],
];

function Fixture() {
  return <div className="goals__scrimless" id="goals-panel" role="dialog" aria-label="Persistent goals" style={{ position: 'static', margin: 16 }}>
    <header className="goals__header"><h2>Goals</h2></header>
    {CASES.map(([label, goal]) => <article className="goals__item" key={label}><h3>{label}</h3><p data-case={label}>Budget: {budgetSummary(goal)}</p></article>)}
    <GoalsEditor mode="create" goal={null} busy={false} error="" onSave={() => undefined} onCancel={() => undefined} />
  </div>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><Fixture /></StrictMode>);
