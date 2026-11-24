import type { DAGAttemptSnapshot, DAGHoldSnapshot, DAGRunSnapshot, DAGTaskCommand, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { isActiveHold } from './DAGJobsShared';

/** The current attempt's local release receipt, when it was released here before its remote outcome was observed. */
export const isLocalAbandonment = (attempt: DAGAttemptSnapshot | undefined) => attempt?.state === 'interrupted'
  ? attempt.results.find((result) => (result.source.kind === 'native_local_abandon' || result.source.kind === 'ordinary_local_abandon') && result.outcome === 'interrupted' && result.source.operation_id === attempt.operation_id)
  : undefined;

/** True when the task's current attempt waits on an open worker hold in this observation. */
export function taskHasActiveHold(run: DAGRunSnapshot, task: DAGTaskSnapshot, holds: readonly DAGHoldSnapshot[]): boolean {
  return task.current_attempt_id !== undefined && holds.some((hold) => hold.run_id === run.run_id && hold.task_id === task.task_id
    && hold.attempt_id === task.current_attempt_id && isActiveHold(hold.state));
}

export interface TaskControlFacts {
  readonly task: DAGTaskSnapshot;
}

export interface LocalRetry {
  readonly source_attempt_id: string;
  readonly source_operation_id: string;
  readonly receipt_id: string;
  readonly native: boolean;
}

const finishedTaskStates = new Set(['completed', 'failed', 'cancelled', 'interrupted']);

export const hasQueuedRetry = (task: DAGTaskSnapshot | undefined): boolean =>
  task?.reason === 'retry_queued' || task?.reason === 'retry_worktree_unconfirmed';

/**
 * True while there is something left to cancel: the current attempt is unfinished and the task has not ended. It is
 * not false because a cancel or a run Stop was already requested, a hold is open, or the last read failed: the host
 * acts on the current attempt at once and a repeat answers lready_cancelling.
 */
export function attemptCancelable(task: DAGTaskSnapshot, attempt: DAGAttemptSnapshot | undefined): boolean {
  return hasQueuedRetry(task) || (attempt !== undefined && ['pending', 'ready', 'running', 'held'].includes(attempt.state) && !finishedTaskStates.has(task.state));
}

/** Task reasons of a Stop, or of a cancel of a held task, that settled the task with nothing running. */
const settledWithNothingRunning = new Set(['run_stopped_after_interruption', 'run_stopped_while_held', 'cancelled_while_held']);

/**
 * True when the task's current attempt can start again as a new attempt: it failed, was cancelled, or was
 * interrupted (its turn ended without a result; the retry accepts that its outcome is unknown), or a Stop settled
 * the task with nothing running. Retrying a task of a stopped run reopens the run. An attempt released here before
 * its outcome was observed is retried through its receipt instead.
 */
export function attemptRetryable(task: DAGTaskSnapshot, attempt: DAGAttemptSnapshot | undefined): boolean {
  if (hasQueuedRetry(task) || attempt === undefined || isLocalAbandonment(attempt) !== undefined) return false;
  return ['failed', 'cancelled', 'interrupted'].includes(attempt.state) || (task.state === 'cancelled' && settledWithNothingRunning.has(task.reason ?? ''));
}

/** The retry button's words: an interrupted attempt says so. */
export const retryLabel = (attempt: DAGAttemptSnapshot | undefined): string => attempt?.state === 'interrupted' ? 'Retry interrupted attempt' : 'Start fresh retry';

/** When a task can be cancelled or retried from Jobs: by the task's own state, never by the state of a read. */
export function taskControls({ task }: TaskControlFacts) {
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  const abandonment = isLocalAbandonment(current);
  const canCancel = attemptCancelable(task, current);
  const canRetry = attemptRetryable(task, current);
  const localRetry: LocalRetry | undefined = !hasQueuedRetry(task) && current && abandonment ? { source_attempt_id: current.attempt_id, source_operation_id: abandonment.source.operation_id, receipt_id: abandonment.source.receipt_id, native: abandonment.source.kind === 'native_local_abandon' } : undefined;
  return { current, abandonment, canCancel, canRetry, localRetry };
}

/** The cancel or retry command for a task. It names the run and the task only: the host acts on the task's current
 * attempt. An acknowledged local retry carries its release receipt. */
export function taskControlCommand(runId: string, taskId: string, action: 'cancel' | 'retry', acknowledged = false, localRetry?: LocalRetry): DAGTaskCommand {
  return { command_id: crypto.randomUUID(), action, run_id: runId, task_id: taskId,
    ...(acknowledged && localRetry ? { acknowledge_unknown_outcome: true, expected_source_operation_id: localRetry.source_operation_id, ...(localRetry.native ? { native_abandon_receipt_id: localRetry.receipt_id } : { orphan_release_receipt_id: localRetry.receipt_id }) } : {}) };
}
