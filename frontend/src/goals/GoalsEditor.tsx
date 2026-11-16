import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import type { GoalBudget, GoalView } from '../bridge/generated/goals.gen';

export interface GoalDraft {
  readonly objective: string;
  readonly completionCriteria: readonly string[];
  readonly constraints: readonly string[];
  readonly permissions: readonly string[];
  readonly budgets: readonly GoalBudget[];
}

interface Props {
  readonly mode: 'create' | 'edit';
  readonly goal: GoalView | null;
  readonly busy: boolean;
  readonly error: string;
  readonly onSave: (draft: GoalDraft) => void;
  readonly onCancel: () => void;
}

interface BudgetDraft { budget_id: string; kind: GoalBudget['kind']; limit: string; unit: string; basis?: GoalBudget['basis'] }
const splitLines = (text: string): readonly string[] => text.split('\n').map((line) => line.trim()).filter(Boolean);
const joinLines = (values: readonly string[]): string => values.join('\n');
const newId = (): string => globalThis.crypto.randomUUID();
const defaultUnit = (kind: GoalBudget['kind']): string => kind === 'elapsed_time' ? 'seconds' : kind === 'observed_tokens' ? 'tokens' : 'USD';
const draftBudget = (budget: GoalBudget): BudgetDraft => ({ ...budget });

export function GoalsEditor({ mode, goal, busy, error, onSave, onCancel }: Props) {
  const [objective, setObjective] = useState(goal?.spec.objective ?? '');
  const [criteria, setCriteria] = useState(joinLines(goal?.spec.completion_criteria ?? []));
  const [constraints, setConstraints] = useState(joinLines(goal?.spec.constraints ?? []));
  const [budgets, setBudgets] = useState<readonly BudgetDraft[]>(goal?.spec.budgets?.map(draftBudget) ?? []);

  useEffect(() => {
    setObjective(goal?.spec.objective ?? '');
    setCriteria(joinLines(goal?.spec.completion_criteria ?? []));
    setConstraints(joinLines(goal?.spec.constraints ?? []));
    setBudgets(goal?.spec.budgets?.map(draftBudget) ?? []);
  }, [goal]);

  const updateBudget = (index: number, update: Partial<BudgetDraft>) => setBudgets((previous) => previous.map((budget, position) => position === index ? { ...budget, ...update } : budget));
  const removeBudget = (index: number) => setBudgets((previous) => previous.filter((_, position) => position !== index));

  return <form className="goals__form" onSubmit={(event) => {
    event.preventDefault();
    onSave({ objective: objective.trim(), completionCriteria: splitLines(criteria), constraints: splitLines(constraints),
      permissions: goal?.spec.permissions ?? [], budgets: budgets.filter((budget) => budget.limit.trim()).map((budget) => ({ ...budget, limit: budget.limit.trim() })) });
  }}>
    <h3>{mode === 'edit' ? 'Edit goal' : 'New goal'}</h3>
    {mode === 'create' && goal && <p className="goals__hint">This creates a new goal for the selected conversation. The completed goal and its receipts stay in history.</p>}
    {error && <p className="goals__error" role="alert"><CodedMessage text={error} /></p>}
    <label>Objective<textarea autoFocus value={objective} onChange={(event) => setObjective(event.target.value)} required maxLength={12000} rows={4} /></label>
    <label>Completion criteria<textarea value={criteria} onChange={(event) => setCriteria(event.target.value)} rows={3} aria-describedby="goals-lines-help" /></label>
    <label>Constraints<textarea value={constraints} onChange={(event) => setConstraints(event.target.value)} rows={3} aria-describedby="goals-lines-help" /></label>
    <span id="goals-lines-help" className="goals__hint">Use one item per line.</span>
    <fieldset className="goals__budgets">
      <legend>Optional budgets</legend>
      {budgets.length === 0 && <p>No budget is selected.</p>}
      {budgets.map((budget, index) => <div className="goals__budget" key={budget.budget_id}>
        <label>Measure<select value={budget.kind} onChange={(event) => {
          const kind = event.target.value as GoalBudget['kind'];
          updateBudget(index, { kind, unit: defaultUnit(kind), ...(kind === 'spend' ? { basis: 'estimated_api_cost' } : { basis: undefined }) });
        }}>
          <option value="elapsed_time">Elapsed time</option><option value="observed_tokens">Tokens not read from cache</option><option value="spend">Spend</option>
        </select></label>
        <label>Limit<input inputMode="decimal" value={budget.limit} onChange={(event) => updateBudget(index, { limit: event.target.value })} required /></label>
        {budget.kind === 'spend' ? <label>Currency unit<input value={budget.unit} maxLength={3} onChange={(event) => updateBudget(index, { unit: event.target.value.toUpperCase() })} aria-label="Spend currency unit, such as USD or EUR" required /></label>
          : <span className="goals__hint">{budget.kind === 'observed_tokens' ? 'Counts new input, cache writes and output; conversation re-read from cache is not counted.' : `Unit: ${budget.unit}`}</span>}
        {budget.kind === 'spend' && <label>Cost basis<select value={budget.basis ?? 'estimated_api_cost'} onChange={(event) => updateBudget(index, { basis: event.target.value as GoalBudget['basis'] })}><option value="estimated_api_cost">Estimated API cost</option>{(budget.basis as string) === 'actual_billed_cost' && <option value="actual_billed_cost">Actual billed cost (not measurable; the goal blocks until you change it)</option>}</select></label>}
        <button type="button" className="goals__button goals__remove-budget" onClick={() => removeBudget(index)}>Remove this budget</button>
      </div>)}
      <button className="goals__button" type="button" onClick={() => setBudgets((previous) => [...previous, { budget_id: newId(), kind: 'elapsed_time', limit: '', unit: 'seconds' }])}>Add a budget</button>
    </fieldset>
    <div className="goals__actions"><button className="goals__button goals__button--primary" type="submit" disabled={busy || !objective.trim()}>{mode === 'edit' ? 'Save changes' : 'Create goal'}</button><button className="goals__button" type="button" disabled={busy} onClick={onCancel}>Cancel</button></div>
  </form>;
}
