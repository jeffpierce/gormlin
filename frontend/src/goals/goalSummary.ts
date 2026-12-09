import type { GoalStep, GoalView } from '../bridge/generated/goals.gen';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';

export const stepsOf = (goal: GoalView): readonly GoalStep[] => goal.spec.steps ?? [];
export const doneCount = (steps: readonly GoalStep[]): number => steps.filter((step) => step.status === 'done').length;

/** "3 of 7 done", or null when the goal has no steps. */
export function stepSummary(goal: GoalView): string | null {
  const steps = stepsOf(goal);
  return steps.length === 0 ? null : `${doneCount(steps)} of ${steps.length} done`;
}

/** The step being worked now: the first in progress, else the first pending. */
export function currentStep(goal: GoalView): GoalStep | undefined {
  const steps = stepsOf(goal);
  return steps.find((step) => step.status === 'in_progress') ?? steps.find((step) => step.status === 'pending');
}

/** The goal's state in one word, as the operator says it. */
export function goalStateWord(goal: GoalView): string {
  return goal.state === 'budget_exhausted' ? 'out of budget' : goal.state;
}

/** The goal's state in the operator's words; blocked carries its cause sentence (the blocker's kind is a host code). */
export function goalStateText(goal: GoalView): string {
  switch (goal.state) {
    case 'active': return 'active';
    case 'paused': return 'paused';
    case 'blocked': return goal.blocker?.cause ? `blocked: ${goal.blocker.cause}` : 'blocked';
    case 'budget_exhausted': return 'out of budget';
    case 'completed': return 'completed';
    case 'stopped': return 'stopped';
  }
}

export const goalIsLive = (goal: GoalView): boolean => goal.state !== 'completed' && goal.state !== 'stopped';
export const goalTargets = (goal: GoalView, conversationId: string): boolean =>
  goal.target.current.conversation_id === conversationId || goal.target.original.conversation_id === conversationId;

export function goalSourceChat(goal: GoalView, catalog: readonly ConversationCatalogEntry[]): string {
  const id = goal.target.current.conversation_id;
  const title = catalog.find((entry) => entry.conversation_id === id)?.title?.trim();
  return title ? `From “${title}”` : `From chat ${id.slice(0, 8)}`;
}
