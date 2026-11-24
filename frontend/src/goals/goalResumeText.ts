import type { GoalView } from '../bridge/generated/goals.gen';

/** What Resume will do from this goal's state, said before the click so the button never promises more than the host does. */
export function resumeHint(goal: GoalView): string {
  switch (goal.state) {
    case 'paused': return 'Makes the goal active so it can continue in this conversation';
    case 'blocked': return `Lets the goal try to continue in this conversation${goal.blocker?.cause ? ` (blocked: ${goal.blocker.cause})` : ''}`;
    case 'budget_exhausted': return 'Checks the budget again: the goal restarts only if the budget has room, so raise it with Edit first';
    default: return 'Resume';
  }
}

/** The label a screen reader hears: the action and the goal it acts on. */
export const resumeLabel = (goal: GoalView): string => `Resume ${goal.spec.objective}. ${resumeHint(goal)}`;
