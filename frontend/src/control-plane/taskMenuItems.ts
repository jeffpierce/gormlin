import type { DAGHoldSnapshot, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { bindRowMenu, type RowMenuItem } from '../primitives/menu/rowMenuTypes';
import { copyFromRowMenu, openFromRowMenu, revealSteerInput } from './rowMenuActions';
import { taskControlCommand, taskControls, taskHasActiveHold } from './taskControls';
import { offeredChange, taskRowMenu } from './taskRowMenu';
import type { DAGTaskActions } from './useDAGTaskActions';

/** What Jobs knows about the selected run that a task menu needs. */
export interface TaskMenuContext {
  readonly run: DAGRunSnapshot;
  readonly holds: readonly DAGHoldSnapshot[];
  readonly selectedTaskId: string;
  readonly taskActions: DAGTaskActions;
  /** The run observation is stale (its last read failed). */
  readonly stale: boolean;
  readonly onSelectTask: (taskId: string) => void;
  readonly onOpenBoard: () => void;
  readonly onOpenConversation: (id: string) => Promise<void>;
  /** Opens a change in the Board's review pane (the same handler as Review this change). */
  readonly reviewProposal?: (proposalId: string) => void;
  /** Selects the task and makes its details visible (the table, when a compact graph hides it). */
  readonly revealTask: (taskId: string) => void;
}

/** A row's own Open tab, when it has one with its own busy and error display. */
export interface TaskRowOpen { readonly opening: boolean; readonly open: (conversationId: string) => void }

const detailsOf = (taskId: string): Element | null => document.querySelector(`[data-task-details="${typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(taskId) : taskId}"]`);

/**
 * A task's menu in Jobs (table row or graph node), bound to the handlers its buttons use: Open tab, Rule on it, the
 * details' Cancel task and Start fresh retry (through taskControls, the details' own rule), Review this change, and
 * the worker controls' correction box. A control command reveals the task so its outcome shows in the details.
 */
export function taskMenuItems(context: TaskMenuContext, task: DAGTaskSnapshot, row?: TaskRowOpen): RowMenuItem[] {
  const hasHold = taskHasActiveHold(context.run, task, context.holds);
  const { current, canCancel, canRetry, localRetry } = taskControls({ task, stale: context.stale, stopRequested: context.run.stop_requested === true, hasHold });
  const busy = context.taskActions.pending || context.taskActions.unanswered;
  const control = (action: 'cancel' | 'retry') => {
    if (!current) return;
    context.revealTask(task.task_id);
    void context.taskActions.issue(taskControlCommand(context.run.run_id, task.task_id, current.attempt_id, action, false, localRetry));
  };
  const conversationId = current?.child.conversation_id ?? '';
  return bindRowMenu(taskRowMenu({ task, selected: task.task_id === context.selectedTaskId, canCancel, canRetry, busy, hasHold,
    opening: row?.opening ?? false, canReview: context.reviewProposal !== undefined, logPath: context.run.log_export?.path }), {
    show_details: () => context.revealTask(task.task_id),
    open_conversation: () => { if (row) row.open(conversationId); else openFromRowMenu(context.onOpenConversation, conversationId, 'jobs'); },
    review_change: () => { const id = offeredChange(current); if (id) context.reviewProposal?.(id); },
    rule: () => { context.onSelectTask(task.task_id); context.onOpenBoard(); },
    steer: () => { context.revealTask(task.task_id); requestAnimationFrame(() => requestAnimationFrame(() => { revealSteerInput(detailsOf(task.task_id)); })); },
    retry: () => control('retry'), cancel: () => control('cancel'),
    copy_task_id: () => copyFromRowMenu(task.task_id, 'task ID', 'jobs'),
    copy_attempt_id: () => copyFromRowMenu(current?.attempt_id ?? '', 'attempt ID', 'jobs'),
    copy_operation_id: () => copyFromRowMenu(current?.operation_id ?? '', 'operation ID', 'jobs'),
    copy_log_path: () => copyFromRowMenu(context.run.log_export?.path ?? '', 'log path', 'jobs'),
  });
}
