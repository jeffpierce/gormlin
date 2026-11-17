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
  /** The run observation is stale (its last read failed). */
  readonly stale: boolean;
  readonly stopRequested: boolean;
  readonly hasHold: boolean;
}

export interface LocalRetry {
  readonly source_attempt_id: string;
  readonly source_operation_id: string;
  readonly receipt_id: string;
  readonly native: boolean;
}

const finishedTaskStates = new Set(['completed', 'failed', 'cancelled', 'interrupted']);

/**
 * True when a cancel can still reach the task: its current attempt is unfinished and not already cancelling, and the
 * task itself has not ended. A task cancelled while its attempt was held keeps that attempt's held state, and the
 * host refuses a second cancel of it.
 */
export function attemptCancelable(task: DAGTaskSnapshot, attempt: DAGAttemptSnapshot | undefined): boolean {
  return attempt !== undefined && ['pending', 'ready', 'running', 'held'].includes(attempt.state) && !attempt.cancel_requested && !finishedTaskStates.has(task.state);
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
  if (attempt === undefined || isLocalAbandonment(attempt) !== undefined) return false;
  return ['failed', 'cancelled', 'interrupted'].includes(attempt.state) || (task.state === 'cancelled' && settledWithNothingRunning.has(task.reason ?? ''));
}

/** The retry button's words: an interrupted attempt says so. */
export const retryLabel = (attempt: DAGAttemptSnapshot | undefined): string => attempt?.state === 'interrupted' ? 'Retry interrupted attempt' : 'Start fresh retry';

/**
 * When a task can be cancelled or retried from Jobs. A held attempt is cancelled through its hold ruling (Rule on
 * it), not here too: two affordances for the same cancel_requested effect is confusing, not extra safety.
 */
export function taskControls({ task, stale, stopRequested, hasHold }: TaskControlFacts) {
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  const abandonment = isLocalAbandonment(current);
  const canCancel = !stale && attemptCancelable(task, current) && !stopRequested && !hasHold;
  const canRetry = !stale && attemptRetryable(task, current);
  const localRetry: LocalRetry | undefined = current && abandonment ? { source_attempt_id: current.attempt_id, source_operation_id: abandonment.source.operation_id, receipt_id: abandonment.source.receipt_id, native: abandonment.source.kind === 'native_local_abandon' } : undefined;
  return { current, abandonment, canCancel, canRetry, localRetry };
}

/** The exact cancel or retry command for the task's current attempt; an acknowledged local retry carries its release receipt. */
export function taskControlCommand(runId: string, taskId: string, attemptId: string, action: 'cancel' | 'retry', acknowledged = false, localRetry?: LocalRetry): DAGTaskCommand {
  return { command_id: crypto.randomUUID(), action, run_id: runId, task_id: taskId, expected_attempt_id: attemptId,
    ...(acknowledged && localRetry ? { acknowledge_unknown_outcome: true, expected_source_operation_id: localRetry.source_operation_id, ...(localRetry.native ? { native_abandon_receipt_id: localRetry.receipt_id } : { orphan_release_receipt_id: localRetry.receipt_id }) } : {}) };
}
