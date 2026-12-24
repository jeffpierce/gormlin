import type { DAGAttemptSnapshot, DAGHoldSnapshot, DAGRunSnapshot, DAGTaskCommand, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { isActiveHold } from './DAGJobsShared';

/** True when the attempt was released locally while its outcome remained unknown. */
export const isLocalAbandonment = (attempt: DAGAttemptSnapshot | undefined): boolean => attempt?.state === 'interrupted'
  && attempt.results.some((result) => (result.source.kind === 'native_local_abandon' || result.source.kind === 'ordinary_local_abandon') && result.outcome === 'interrupted' && result.source.operation_id === attempt.operation_id);

export const abandonedRetryWarning = 'The previous outcome is unknown. Retrying may repeat external effects.';

/** True when the task's current attempt waits on an open worker hold in this observation. */
export function taskHasActiveHold(run: DAGRunSnapshot, task: DAGTaskSnapshot, holds: readonly DAGHoldSnapshot[]): boolean {
  return task.current_attempt_id !== undefined && holds.some((hold) => hold.run_id === run.run_id && hold.task_id === task.task_id
    && hold.attempt_id === task.current_attempt_id && isActiveHold(hold.state));
}

export interface TaskControlFacts {
  readonly task: DAGTaskSnapshot;
}

const finishedTaskStates = new Set(['completed', 'failed', 'cancelled', 'interrupted']);

export const hasQueuedRetry = (task: DAGTaskSnapshot | undefined): boolean =>
  task?.reason === 'retry_queued' || task?.reason === 'retry_worktree_unconfirmed';

/** True when the worktree of the task's next start could not be made. That start has no attempt, so the task's own field says it. */
const heldForWorktree = (task: DAGTaskSnapshot): boolean => task.state === 'held' && task.worktree_held === true;

/**
 * True while there is something left to cancel: the task is held for its worktree, or the current attempt is unfinished and the task has not ended. It is
 * not false because a cancel or a run Stop was already requested, a hold is open, or the last read failed: the host
 * acts on the current attempt at once and a repeat answers lready_cancelling.
 */
export function attemptCancelable(task: DAGTaskSnapshot, attempt: DAGAttemptSnapshot | undefined): boolean {
  return hasQueuedRetry(task) || heldForWorktree(task) || (attempt !== undefined && ['pending', 'ready', 'running', 'held'].includes(attempt.state) && !finishedTaskStates.has(task.state));
}

/** Task reasons of a Stop, or of a cancel of a held task, that settled the task with nothing running. */
const settledWithNothingRunning = new Set(['run_stopped_after_interruption', 'run_stopped_while_held', 'cancelled_while_held']);

/**
 * True when the task's current attempt can start again as a new attempt: it failed, was cancelled, or was
 * interrupted (its turn ended without a result; the retry accepts that its outcome is unknown), or a Stop settled
 * the task with nothing running. Retrying a task of a stopped run reopens the run. A task held for its worktree starts
 * again without an attempt to replace; the host refuses a retry of a completed attempt.
 */
export function attemptRetryable(task: DAGTaskSnapshot, attempt: DAGAttemptSnapshot | undefined): boolean {
  if (heldForWorktree(task)) return true;
  if (hasQueuedRetry(task) || attempt === undefined || attempt.state === 'completed') return false;
  return ['failed', 'cancelled', 'interrupted'].includes(attempt.state) || (task.state === 'cancelled' && settledWithNothingRunning.has(task.reason ?? ''));
}

/** The retry button identifies the kind of attempt it will replace. */
export function retryLabel(attempt: DAGAttemptSnapshot | undefined): string {
  if (isLocalAbandonment(attempt)) return 'Retry as new task';
  return attempt?.state === 'interrupted' ? 'Retry interrupted attempt' : 'Start fresh retry';
}

/** When a task can be cancelled or retried from Jobs: by the task's own state, never by the state of a read. */
export function taskControls({ task }: TaskControlFacts) {
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  const abandonment = isLocalAbandonment(current);
  const canCancel = attemptCancelable(task, current);
  const canRetry = attemptRetryable(task, current);
  return { current, abandonment, canCancel, canRetry };
}

/** The host acts on the task's current attempt. */
export function taskControlCommand(runId: string, taskId: string, action: 'cancel' | 'retry'): DAGTaskCommand {
  return { command_id: crypto.randomUUID(), action, run_id: runId, task_id: taskId };
}
