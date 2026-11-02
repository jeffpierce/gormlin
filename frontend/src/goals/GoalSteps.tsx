import type { GoalStep } from '../bridge/generated/goals.gen';
import './GoalSummary.css';

const GLYPH: Record<GoalStep['status'], string> = { pending: '○', in_progress: '◐', done: '●' };
const WORD: Record<GoalStep['status'], string> = { pending: 'pending', in_progress: 'in progress', done: 'done' };

/** The goal's step checklist: the one todo list of the conversation. */
export function GoalSteps({ steps, label }: { readonly steps: readonly GoalStep[]; readonly label: string }) {
  return <ol className="goalSteps" aria-label={label}>
    {steps.map((step, index) => <li key={index} className="goalSteps__item" data-status={step.status}>
      <span className="goalSteps__glyph" aria-hidden="true">{GLYPH[step.status]}</span>
      <span className="goalSteps__text">{step.text}</span>
      <span className="goalSteps__sr"> ({WORD[step.status]})</span>
    </li>)}
  </ol>;
}
