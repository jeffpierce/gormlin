import type { HostClient } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { GoalRunRef, GoalStep, GoalView } from '../bridge/generated/goals.gen';
import { currentStep, goalIsLive, goalStateText, stepSummary, stepsOf } from '../goals/goalSummary';
import { stateFor } from '../state-vocab';
import type { BoardRow } from './boardWork';

/** The goal behind a Board row: enough to show its steps and Jobs and to send pause, resume and stop. */
export interface BoardGoal {
  readonly goalId: string;
  readonly revision: number;
  readonly state: GoalView['state'];
  readonly scope: { readonly conversation_id: string; readonly standing_agent_id: string };
  readonly steps: readonly GoalStep[];
  readonly runs: readonly GoalRunRef[];
  readonly runsMore: boolean;
}

/** How many standing agents the Board reads goals for in one pass. */
export const BOARD_GOAL_AGENTS = 12;
const trim = (text: string, max: number) => { const flat = text.replace(/\s+/g, ' ').trim(); return flat.length > max ? `${flat.slice(0, max - 1)}…` : flat; };

/** One Board row for a goal that is not completed or stopped. */
export function goalRow(goal: GoalView, scope: BoardGoal['scope']): BoardRow {
  const steps = stepsOf(goal);
  const live = goal.state === 'active';
  const state = live ? stateFor('running') : stateFor('holding');
  const note = goal.state === 'active' ? undefined : goalStateText(goal);
  const now = currentStep(goal);
  const latest = goal.progress.length ? goal.progress[goal.progress.length - 1].summary : '';
  const task = [stepSummary(goal), now ? `now: ${now.text}` : ''].filter(Boolean).join(' · ') || latest || 'No steps yet';
  const data: BoardGoal = { goalId: goal.goal_id, revision: goal.revision, state: goal.state, scope, steps, runs: goal.runs ?? [], runsMore: goal.runs_more === true };
  const done = steps.filter((step) => step.status === 'done').length;
  return { key: `goal:${goal.goal_id}`, live: true, kind: 'goal', name: trim(goal.spec.objective, 80), state, ...(note ? { note } : {}), task,
    ...(steps.length > 0 ? { progress: { done, total: steps.length } } : {}), startedAt: goal.created_at,
    conversationId: goal.target.current.conversation_id, noTabReason: '', goal: data, stop: { kind: 'goal', goal: data } };
}

/** Reads live goals for the standing agents in the catalog (a read lists the agent's goals across its conversations). */
export async function readBoardGoals(client: HostClient, catalog: readonly ConversationCatalogEntry[]): Promise<{ rows: BoardRow[]; note: string }> {
  const agents = new Map<string, string>();
  for (const entry of catalog) if (!agents.has(entry.standing_agent_id)) agents.set(entry.standing_agent_id, entry.conversation_id);
  const picked = [...agents].slice(0, BOARD_GOAL_AGENTS);
  const seen = new Set<string>();
  const rows: BoardRow[] = [];
  await Promise.all(picked.map(async ([standingAgentId, conversationId]) => {
    const scope = { conversation_id: conversationId, standing_agent_id: standingAgentId };
    const reply = await client.readGoals(scope, { allPages: true, excludeCompleted: true, projection: 'current' });
    for (const goal of reply.goals) {
      if (!goalIsLive(goal) || seen.has(goal.goal_id)) continue;
      seen.add(goal.goal_id);
      rows.push(goalRow(goal, { conversation_id: goal.target.current.conversation_id || conversationId, standing_agent_id: standingAgentId }));
    }
  }));
  const note = agents.size > picked.length ? `Goals were read for ${picked.length} of ${agents.size} standing agents.` : '';
  return { rows, note };
}
