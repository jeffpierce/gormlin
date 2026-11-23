import type { RowMenuChoice } from '../primitives/menu/rowMenuTypes';
import type { BoardKind, BoardRow } from './boardWork';
import type { BoardPendingAction } from './useBoardWork';

export type BoardRowMenuKey = 'show_run' | 'open_conversation' | 'pause_goal' | 'resume_goal' | 'stop' | 'archive'
  | 'copy_run_id' | 'copy_job_id' | 'copy_command' | 'delete';

/** What the row shows right now, as its buttons read it. */
export interface BoardRowFacts {
  readonly recent: boolean;
  readonly pending?: BoardPendingAction;
  readonly fileBusy: boolean;
  readonly setupStale: boolean;
  /** The row offers Pause/Resume (the list passed a goal handler). */
  readonly goalActions: boolean;
  /** The row offers Archive/Delete (the list passed both handlers). */
  readonly fileActions: boolean;
  /** The Delete confirmation is already showing. */
  readonly confirming: boolean;
  readonly opening: boolean;
}

const STOP_LABEL: Partial<Record<BoardKind, string>> = { 'dag-run': 'Stop run', command: 'Stop command', goal: 'Stop goal', 'embedding-setup': 'Stop setup' };
const PAUSABLE = ['paused', 'blocked', 'budget_exhausted'];

/**
 * A Board row's menu: the same actions as the row's buttons, under the same conditions, plus copying its ids.
 * Stop, Pause and Resume are for Active agents and are offered whenever the work is live, whatever is pending or\n * stale: they act at once and a repeat is a success. Archive and Delete are for Recent jobs with a job file.
 */
export function boardRowMenu(row: BoardRow, facts: BoardRowFacts): RowMenuChoice<BoardRowMenuKey>[] {
  const items: RowMenuChoice<BoardRowMenuKey>[] = [];
  const add = (key: BoardRowMenuKey, label: string, group: RowMenuChoice['group'], actedOn: string) => items.push({ key, label, group, actedOn });
  if (row.runId && (row.kind === 'dag-run' || row.kind === 'dag-worker')) add('show_run', 'Show run details', 'open', row.runId);
  if (row.conversationId && !facts.opening) add('open_conversation', row.kind === 'dag-run' ? 'Open parent conversation' : 'Open conversation', 'open', row.conversationId);
  const goal = row.goal;
  if (!facts.recent && goal && facts.goalActions) {
    if (goal.state === 'active') add('pause_goal', 'Pause goal', 'act', goal.goalId);
    if (PAUSABLE.includes(goal.state)) add('resume_goal', 'Resume goal', 'act', goal.goalId);
  }
  const fileOk = facts.recent && Boolean(row.jobId) && facts.fileActions && !facts.fileBusy && !facts.setupStale && !facts.confirming;
  if (fileOk) add('archive', 'Archive', 'act', row.jobId!);
  if (row.runId) add('copy_run_id', 'Copy run ID', 'copy', row.runId);
  if (row.jobId && row.jobId !== row.runId) add('copy_job_id', 'Copy job ID', 'copy', row.jobId);
  if (row.kind === 'command' && row.jobId) add('copy_command', 'Copy command', 'copy', row.jobId);
  if (!facts.recent && row.stop.kind !== 'none') add('stop', STOP_LABEL[row.kind] ?? 'Stop', 'danger', row.runId ?? row.jobId ?? row.key);
  if (fileOk) add('delete', 'Delete…', 'danger', row.jobId!);
  return items;
}

/** The facts an archived row's buttons read. */
export interface ArchivedRowFacts {
  readonly kind: string;
  readonly id: string;
  readonly ownerConversationId: string;
  readonly busy: boolean;
  readonly setupStale: boolean;
  readonly confirming: boolean;
  readonly opening: boolean;
}

export type ArchivedRowMenuKey = 'open_parent' | 'unarchive' | 'copy_id' | 'delete';

/** An archived job's menu: Unarchive and Delete as its buttons offer them, its parent conversation, and its id. */
export function archivedRowMenu(facts: ArchivedRowFacts): RowMenuChoice<ArchivedRowMenuKey>[] {
  const items: RowMenuChoice<ArchivedRowMenuKey>[] = [];
  const actionable = !facts.busy && !facts.setupStale && !facts.confirming;
  if (facts.ownerConversationId && !facts.opening) items.push({ key: 'open_parent', label: 'Open parent conversation', group: 'open', actedOn: facts.ownerConversationId });
  if (actionable) items.push({ key: 'unarchive', label: 'Unarchive', group: 'act', actedOn: facts.id });
  items.push({ key: 'copy_id', label: facts.kind === 'dag' ? 'Copy run ID' : 'Copy job ID', group: 'copy', actedOn: facts.id });
  if (actionable) items.push({ key: 'delete', label: 'Delete…', group: 'danger', actedOn: facts.id });
  return items;
}
