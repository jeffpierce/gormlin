import type { GoalAction, GoalView } from '../bridge/generated/goals.gen';
import { GoalAccountingPanel } from './GoalAccountingPanel';
import { GoalRuns } from './GoalRuns';
import { budgetSummary } from './goalBudgetText';
import { goalIsLive, goalStateWord } from './goalSummary';
import { resumeHint, resumeLabel } from './goalResumeText';

interface Props {
  readonly goal: GoalView;
  readonly busy: boolean;
  readonly onEdit: (goal: GoalView) => void;
  readonly onReopen: (goal: GoalView) => void;
  readonly onEfficiency: (goal: GoalView) => void;
  readonly onAction: (goal: GoalView, action: Extract<GoalAction, 'pause' | 'resume' | 'stop'>) => void;
}

export function GoalCard({ goal, busy, onEdit, onReopen, onEfficiency, onAction }: Props) {
  const latestProgress = goal.progress.length ? goal.progress[goal.progress.length - 1] : undefined;
  const completion = [...goal.receipts].reverse().find((receipt) => receipt.completion)?.completion;
  const finished = !goalIsLive(goal);
  const stateWord = goalStateWord(goal);
  return <article className={finished ? 'goals__item goals__item--finished' : 'goals__item'}>
    <h3>{goal.spec.objective}</h3>
    <p className="goals__state">{finished ? `${stateWord.charAt(0).toUpperCase()}${stateWord.slice(1)} (finished)` : stateWord}</p>
    {latestProgress && <p>Progress: {latestProgress.summary}</p>}
    {completion && <p className="goals__completion">Completion: {completion.summary}</p>}
    <p>Budget: {budgetSummary(goal)}</p>
    <GoalRuns runs={goal.runs ?? []} runsMore={goal.runs_more === true} />
    {goal.state === 'blocked' && goal.blocker?.cause && <p className="goals__cause">{goal.blocker.cause}</p>}
    <GoalAccountingPanel live={goal.accounting} snapshots={goal.completion_accounting} />
    <div className="goals__actions">
      {goal.state === 'completed'
        ? <><button type="button" className="goals__button goals__button--primary" onClick={() => onReopen(goal)} disabled={busy}>Reopen as new goal</button>
          <button type="button" className="goals__button" onClick={() => onEfficiency(goal)} disabled={busy}>Efficiency comparison</button></>
        : <button type="button" className="goals__button" onClick={() => onEdit(goal)} disabled={busy}>Edit</button>}
      {goal.state === 'active' && <button type="button" className="goals__button" onClick={() => onAction(goal, 'pause')} title="Pauses the goal; running work finishes, nothing new starts" disabled={busy}>Pause</button>}
      {['paused', 'stopped', 'blocked', 'budget_exhausted'].includes(goal.state) && <button type="button" className="goals__button" onClick={() => onAction(goal, 'resume')} title={busy ? 'Waiting for the last goal change to finish' : resumeHint(goal)} aria-label={resumeLabel(goal)} disabled={busy}>Resume</button>}
      {!['stopped', 'completed'].includes(goal.state) && <button type="button" className="goals__button goals__stop" onClick={() => onAction(goal, 'stop')}
        title="Stops the goal and cancels its running work" aria-label={`Stop ${goal.spec.objective}; stops the goal and cancels its running work`} disabled={busy}>Stop goal</button>}
    </div>
  </article>;
}
