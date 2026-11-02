import type { GoalStep } from '../bridge/generated/plan.gen';
import './PlanCard.css';

export const PLAN_MAX_STEPS = 50;
export const PLAN_MAX_STEP_CHARS = 200;

/** Why these steps cannot be approved, or null when they can. */
export function stepsProblem(steps: readonly GoalStep[]): string | null {
  if (steps.length === 0) return 'A plan needs at least one step.';
  if (steps.length > PLAN_MAX_STEPS) return `A plan holds at most ${PLAN_MAX_STEPS} steps.`;
  const empty = steps.findIndex((step) => step.text.trim() === '');
  if (empty >= 0) return `Step ${empty + 1} is empty.`;
  const long = steps.findIndex((step) => Array.from(step.text).length > PLAN_MAX_STEP_CHARS);
  return long >= 0 ? `Step ${long + 1} is longer than ${PLAN_MAX_STEP_CHARS} characters.` : null;
}

/** Edits the ordered step list the goal will be created with. */
export function PlanStepsEditor({ steps, onChange }: { readonly steps: readonly GoalStep[]; readonly onChange: (steps: readonly GoalStep[]) => void }) {
  const set = (index: number, text: string) => onChange(steps.map((step, i) => i === index ? { ...step, text } : step));
  const move = (index: number, by: number) => {
    const next = [...steps];
    const target = index + by;
    if (target < 0 || target >= next.length) return;
    [next[index], next[target]] = [next[target], next[index]];
    onChange(next);
  };
  return <div className="planStepsEditor" role="group" aria-label="Steps">
    {steps.map((step, index) => <div className="planStepsEditor__row" key={index}>
      <span aria-hidden="true">{index + 1}.</span>
      <input type="text" value={step.text} aria-label={`Step ${index + 1}`} maxLength={PLAN_MAX_STEP_CHARS} onChange={(event) => set(index, event.target.value)} />
      <button type="button" aria-label={`Move step ${index + 1} up`} disabled={index === 0} onClick={() => move(index, -1)}>↑</button>
      <button type="button" aria-label={`Move step ${index + 1} down`} disabled={index === steps.length - 1} onClick={() => move(index, 1)}>↓</button>
      <button type="button" aria-label={`Remove step ${index + 1}`} onClick={() => onChange(steps.filter((_, i) => i !== index))}>Remove</button>
    </div>)}
    <button type="button" disabled={steps.length >= PLAN_MAX_STEPS} onClick={() => onChange([...steps, { text: '', status: 'pending' }])}>Add a step</button>
  </div>;
}
