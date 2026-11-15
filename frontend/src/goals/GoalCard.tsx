import type { GoalAction, GoalView } from '../bridge/generated/goals.gen';
import { GoalAccountingPanel } from './GoalAccountingPanel';
import { GoalRuns } from './GoalRuns';
import { hasOllamaVendor, OLLAMA_RATE_PROVENANCE } from '../usage/usageOllamaProvenance';

interface Props {
  readonly goal: GoalView;
  readonly busy: boolean;
  readonly onEdit: (goal: GoalView) => void;
  readonly onReopen: (goal: GoalView) => void;
  readonly onEfficiency: (goal: GoalView) => void;
  readonly onAction: (goal: GoalView, action: Extract<GoalAction, 'pause' | 'resume' | 'stop'>) => void;
}

function budgetSummary(goal: GoalView): string {
  const budgets = goal.spec.budgets ?? [];
  if (budgets.length === 0) return 'No budget selected';
  return budgets.map((budget) => {
    const observation = goal.budget_observations.find((item) => item.budget_id === budget.budget_id);
    if (!observation) return `${budget.limit} ${budget.unit} selected · measurement not observed`;
    const amount = observation.observed_value === null || observation.observed_value === undefined ? 'Not observed' : observation.observed_value;
    const headroom = observation.state === 'within_limit' && observation.coverage === 'complete' && amount !== 'Not observed' && observation.unit === budget.unit
      ? subtractDecimal(budget.limit, amount) : null;
    const provenance = budget.basis === 'estimated_api_cost' && observation.observed_value != null && hasOllamaVendor(observation.vendor_ids ?? []) ? ` · ${OLLAMA_RATE_PROVENANCE}` : '';
    return `${amount} ${observation.unit} of ${budget.limit} · ${observation.coverage}${headroom === null ? '' : ` · ${headroom} ${budget.unit} headroom`}${observation.reason ? ` (${observation.reason})` : ''}${provenance}`;
  }).join('; ');
}

function subtractDecimal(limit: string, observed: string): string | null {
  const parse = (value: string) => {
    const match = /^(\d+)(?:\.(\d+))?$/.exec(value);
    return match ? { whole: match[1], fraction: match[2] ?? '' } : null;
  };
  const left = parse(limit);
  const right = parse(observed);
  if (!left || !right) return null;
  const precision = Math.max(left.fraction.length, right.fraction.length);
  const scale = 10n ** BigInt(precision);
  const units = (value: { whole: string; fraction: string }) => BigInt(value.whole) * scale + BigInt(value.fraction.padEnd(precision, '0') || '0');
  const remaining = units(left) - units(right);
  if (remaining < 0n) return null;
  const whole = remaining / scale;
  const fraction = (remaining % scale).toString().padStart(precision, '0').replace(/0+$/, '');
  return fraction ? `${whole}.${fraction}` : whole.toString();
}

export function GoalCard({ goal, busy, onEdit, onReopen, onEfficiency, onAction }: Props) {
  const latestProgress = goal.progress.length ? goal.progress[goal.progress.length - 1] : undefined;
  const completion = [...goal.receipts].reverse().find((receipt) => receipt.completion)?.completion;
  return <article className="goals__item">
    <h3>{goal.spec.objective}</h3>
    <p className="goals__state">{goal.state} · revision {goal.revision}</p>
    {latestProgress && <p>Progress: {latestProgress.summary}</p>}
    {completion && <p className="goals__completion">Completion: {completion.summary}</p>}
    <p>Budget: {budgetSummary(goal)}</p>
    <GoalRuns runs={goal.runs ?? []} runsMore={goal.runs_more === true} />
    {goal.blocker && <p className="goals__cause">{goal.blocker.kind}: {goal.blocker.cause}{goal.blocker.missing_coverage?.length ? ` · Missing: ${goal.blocker.missing_coverage.join(', ')}` : ''}</p>}
    {goal.target.chain_state !== 'current' && <p className="goals__cause">Target {goal.target.chain_state}{goal.target.chain_reason ? `: ${goal.target.chain_reason}` : ''}</p>}
    <GoalAccountingPanel live={goal.accounting} snapshots={goal.completion_accounting} unallocated={goal.unallocated_usage_attempt_ids} />
    <div className="goals__actions">
      {goal.state === 'completed'
        ? <><button type="button" className="goals__button goals__button--primary" onClick={() => onReopen(goal)} disabled={busy}>Reopen as new goal</button>
          <button type="button" className="goals__button" onClick={() => onEfficiency(goal)} disabled={busy}>Efficiency comparison</button></>
        : <button type="button" className="goals__button" onClick={() => onEdit(goal)} disabled={busy}>Edit</button>}
      {goal.state === 'active' && <button type="button" className="goals__button" onClick={() => onAction(goal, 'pause')} title="Pauses the goal; running work finishes, nothing new starts" disabled={busy}>Pause</button>}
      {['paused', 'stopped', 'blocked', 'budget_exhausted'].includes(goal.state) && <button type="button" className="goals__button" onClick={() => onAction(goal, 'resume')} disabled={busy}>Resume</button>}
      {!['stopped', 'completed'].includes(goal.state) && <button type="button" className="goals__button goals__stop" onClick={() => onAction(goal, 'stop')}
        title="Stops the goal and cancels its running work" aria-label={`Stop ${goal.spec.objective}; stops the goal and cancels its running work`} disabled={busy}>Stop goal</button>}
    </div>
    <details><summary>Receipts and cancellation observations</summary>
      {goal.receipts.map((receipt) => <div key={receipt.receipt_id}>
        <p>{receipt.action} · {receipt.state} · {new Date(receipt.created_at).toLocaleString()} · {receipt.receipt_id}</p>
        {receipt.cancellation_observation && <p>Cancellation observation: {receipt.cancellation_observation}</p>}
        {receipt.blocker && <p className="goals__cause">Reported blocker ({receipt.blocker.kind}): {receipt.blocker.cause}. The goal remains {goal.state}.</p>}
      </div>)}
      {goal.continuations.map((decision) => <div key={decision.decision_id}>
        <p>Continuation {decision.outcome} · {decision.boundary_command_id ?? decision.boundary_operation_id} · {decision.decision_id}</p>
        {decision.recovery_observations?.map((observation, index) => <p key={`${decision.decision_id}:recovery:${index}`}>
          Recovery {observation.disposition}{observation.cause_code ? ` · ${observation.cause_code}` : ''}{observation.cause ? `: ${observation.cause}` : ''}
          {` · ${observation.target.conversation_id} · ${new Date(observation.observed_at).toLocaleString()}`}
          {observation.route ? ` · ${observation.route.vendor_model_id} · config ${observation.route.configuration_revision}` : ''}
        </p>)}
      </div>)}
      {goal.cancellations.map((cancellation) => <p key={`${cancellation.operation_id}:${cancellation.observed_at}`}>Cancellation {cancellation.state}: {cancellation.operation_id}{cancellation.cause ? ` · ${cancellation.cause}` : ''}</p>)}
    </details>
  </article>;
}
