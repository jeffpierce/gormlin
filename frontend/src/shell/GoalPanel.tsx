import { CodedMessage } from './CodedMessage';
import { useState } from 'react';
import { GoalRuns } from '../goals/GoalRuns';
import { GoalSteps } from '../goals/GoalSteps';
import { currentStep, goalStateText, stepSummary, stepsOf } from '../goals/goalSummary';
import type { ActiveGoal } from './useActiveGoal';
import './PlanCard.css';

/**
 * The goal line above the composer: one line saying what the goal is and where it stands, so the
 * conversation keeps its room. Opening it shows the step checklist, the goal's Jobs and the
 * pause/resume/stop controls. Renders nothing without a goal.
 */
export function GoalPanel({ active, onOpenRun }: { readonly active: ActiveGoal; readonly onOpenRun: (runId: string) => void }) {
  const [open, setOpen] = useState(false);
  const { goal } = active;
  if (!goal) return null;
  const steps = stepsOf(goal);
  const summary = [stepSummary(goal), goalStateText(goal)].filter(Boolean).join(' · ');
  const now = currentStep(goal);
  return <section className="goalPanel" aria-label={`Goal, ${summary}`} data-state={goal.state}>
    <button type="button" className="goalPanel__toggle target-size" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span className="goalPanel__title"><span aria-hidden="true">{open ? '▾' : '▸'} </span>Goal: {goal.spec.objective}</span><span className="goalPanel__summary">{summary}</span>
    </button>
    {open && <div className="goalPanel__body" role="region" aria-label="Goal details" tabIndex={0}>
      {now && goal.state === 'active' ? <p className="goalPanel__now">Now: {now.text}</p> : null}
      {goal.blocker ? <p className="goalPanel__cause">{goal.blocker.kind}: {goal.blocker.cause}</p> : null}
      {steps.length > 0 ? <GoalSteps steps={steps} label="Goal steps" /> : <p className="goalPanel__empty">This goal has no steps.</p>}
      <GoalRuns runs={goal.runs ?? []} runsMore={goal.runs_more === true} onOpenRun={onOpenRun} />
      {active.error ? <p className="planCard__error" role="alert"><CodedMessage text={active.error} /></p> : null}
      <div className="goalPanel__actions">
        {goal.state === 'active' && <button type="button" className="target-size" disabled={active.busy} title="Pauses the goal; running work finishes, nothing new starts" onClick={() => active.control('pause')}>Pause</button>}
        {['paused', 'blocked', 'budget_exhausted'].includes(goal.state) && <button type="button" className="target-size" disabled={active.busy} onClick={() => active.control('resume')}>Resume</button>}
        <button type="button" className="target-size" disabled={active.busy} title="Stops the goal and cancels its running work" onClick={() => active.control('stop')}>Stop goal</button>
      </div>
    </div>}
  </section>;
}
