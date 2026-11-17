import type { DAGAttemptSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import type { RowMenuChoice } from '../primitives/menu/rowMenuTypes';
import { retryLabel } from './taskControls';

export type TaskRowMenuKey = 'show_details' | 'open_conversation' | 'review_change' | 'rule' | 'steer' | 'retry'
  | 'copy_task_id' | 'copy_attempt_id' | 'copy_operation_id' | 'copy_log_path' | 'cancel';

/** A worker that is mid-turn can be steered; its live controls say whether this one can be right now. */
export const steerableAttempt = (attempt: DAGAttemptSnapshot | undefined): attempt is DAGAttemptSnapshot & { readonly operation_id: string } =>
  attempt !== undefined && attempt.state === 'running' && !attempt.cancel_requested && Boolean(attempt.operation_id);

/** The proposal id of a change the attempt's worktree offers for review. */
export const offeredChange = (attempt: DAGAttemptSnapshot | undefined): string | undefined =>
  attempt?.worktree?.state === 'offered' && attempt.worktree.proposal_id ? attempt.worktree.proposal_id : undefined;

export interface TaskRowFacts {
  readonly task: DAGTaskSnapshot;
  /** The task is the selected one, so its details are already shown. */
  readonly selected: boolean;
  /** From taskControls: the same rule as the details' Cancel task and Start fresh retry buttons. */
  readonly canCancel: boolean;
  readonly canRetry: boolean;
  /** A task control command is pending or unanswered; the details' buttons are disabled meanwhile. */
  readonly busy: boolean;
  /** The current attempt waits on an open worker hold (the row's Rule on it). */
  readonly hasHold: boolean;
  readonly opening: boolean;
  /** This surface can open a change in the Board's review pane. */
  readonly canReview: boolean;
  readonly logPath?: string;
}

/** A Jobs task row's (and its graph node's) menu. */
export function taskRowMenu(facts: TaskRowFacts): RowMenuChoice<TaskRowMenuKey>[] {
  const { task } = facts;
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  const items: RowMenuChoice<TaskRowMenuKey>[] = [];
  const add = (key: TaskRowMenuKey, label: string, group: RowMenuChoice['group'], actedOn: string) => items.push({ key, label, group, actedOn });
  if (!facts.selected) add('show_details', 'Show details', 'open', task.task_id);
  if (current?.child.conversation_id && !facts.opening) add('open_conversation', 'Open worker conversation', 'open', current.child.conversation_id);
  const change = offeredChange(current);
  if (change && facts.canReview) add('review_change', 'Review change', 'open', change);
  if (facts.hasHold) add('rule', 'Rule on hold', 'act', task.task_id);
  if (steerableAttempt(current)) add('steer', 'Steer worker…', 'act', current.operation_id);
  if (facts.canRetry && !facts.busy) add('retry', retryLabel(current), 'act', task.task_id);
  add('copy_task_id', 'Copy task ID', 'copy', task.task_id);
  if (current) add('copy_attempt_id', 'Copy attempt ID', 'copy', current.attempt_id);
  if (current?.operation_id) add('copy_operation_id', 'Copy operation ID', 'copy', current.operation_id);
  if (facts.logPath) add('copy_log_path', 'Copy log path', 'copy', task.task_id);
  if (facts.canCancel && !facts.busy) add('cancel', 'Cancel task', 'danger', task.task_id);
  return items;
}

export type LaneMenuKey = 'open_conversation' | 'open_parent' | 'show_task' | 'steer' | 'dismiss'
  | 'copy_task_id' | 'copy_attempt_id' | 'copy_operation_id' | 'stop';

/** What a Board agent lane's buttons read. */
export interface LaneFacts {
  readonly agentId: string;
  readonly childId?: string;
  readonly parentOnly: boolean;
  readonly parentConversationId?: string;
  readonly opening: boolean;
  readonly taskId?: string;
  readonly attempt?: DAGAttemptSnapshot;
  /** The lane's Stop rule, and whether a task command is already in flight. */
  readonly canStop: boolean;
  readonly stopBusy: boolean;
  readonly canDismiss: boolean;
}

/** A Board agent lane's menu: its Open tab, Open parent, Stop and Dismiss, its task in Jobs, Steer, and ids. */
export function laneMenu(facts: LaneFacts): RowMenuChoice<LaneMenuKey>[] {
  const items: RowMenuChoice<LaneMenuKey>[] = [];
  const add = (key: LaneMenuKey, label: string, group: RowMenuChoice['group'], actedOn: string) => items.push({ key, label, group, actedOn });
  if (!facts.parentOnly && facts.childId && !facts.opening) add('open_conversation', 'Open worker conversation', 'open', facts.childId);
  if (facts.parentConversationId && !facts.opening) add('open_parent', 'Open parent conversation', 'open', facts.parentConversationId);
  if (facts.taskId) add('show_task', 'Show task in Jobs', 'open', facts.taskId);
  if (steerableAttempt(facts.attempt)) add('steer', 'Steer worker…', 'act', facts.attempt.operation_id);
  if (facts.canDismiss) add('dismiss', 'Dismiss from Board', 'act', facts.agentId);
  if (facts.taskId) add('copy_task_id', 'Copy task ID', 'copy', facts.taskId);
  if (facts.attempt) add('copy_attempt_id', 'Copy attempt ID', 'copy', facts.attempt.attempt_id);
  if (facts.attempt?.operation_id) add('copy_operation_id', 'Copy operation ID', 'copy', facts.attempt.operation_id);
  if (facts.canStop && !facts.stopBusy && facts.taskId) add('stop', 'Stop task', 'danger', facts.taskId);
  return items;
}
