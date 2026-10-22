/**
 * Strict codec for optional retained review command history. The schema name
 * remains compatible with existing records; it grants no admission authority.
 *
 * Persisted storage is untrusted input: every record is bounded before it is
 * parsed, rejects unknown fields, and must agree with its own storage key.
 * Nothing here touches storage or the bridge.
 */
import type { ReviewActionReceipt, ReviewCommand, ReviewFeedbackReceipt } from '../bridge/reviewWire';
import { validReviewRepositoryResults } from '../bridge/reviewRepositoryResults';

export const REVIEW_JOURNAL_SCHEMA = 'gormlin.review.command-retention.v1' as const;
export const MAX_JOURNAL_ENTRIES = 128;
export const MAX_JOURNAL_BYTES = 10 * 1024 * 1024;
export const MAX_FEEDBACK_BYTES = 64 * 1024;
export const MAX_PATH_BYTES = 4096;
export const MAX_ID_BYTES = 256;
/** One record: escaped 64 KiB feedback can inflate six-fold, plus a receipt. */
export const MAX_RECORD_BYTES = 512 * 1024;

export type ReviewJournalAction = ReviewCommand['action'];
export interface ReviewJournalEntry {
  readonly schema_version: typeof REVIEW_JOURNAL_SCHEMA; readonly principal_id: string;
  readonly run_id: string; readonly proposal_id: string; readonly revision: number; readonly digest: string;
  readonly action: ReviewJournalAction; readonly command: ReviewCommand; readonly receipt?: ReviewActionReceipt;
}

export const REVIEW_JOURNAL_ACTIONS: readonly ReviewJournalAction[] = ['approve', 'request_changes', 'open_editor', 'revert', 'reconcile', 'repair_index', 'reconcile_revert', 'repair_revert'];
const RECEIPT_STATES = ['queued', 'running', 'ref_pending', 'completed', 'partial', 'failed', 'uncertain', 'launching', 'launched', 'reconciling', 'repairing_index', 'repairing_revert', 'reconciled'];
const FEEDBACK_STAGES = ['queued', 'planned', 'admission', 'dispatch', 'result'];
const encoder = new TextEncoder();

export const byteLength = (value: string): number => encoder.encode(value).length;
const plainObject = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value);
const onlyKeys = (value: Record<string, unknown>, allowed: readonly string[]) => Object.keys(value).every((key) => allowed.includes(key));
const hasControl = (value: string) => /[\u0000-\u001f\u007f-\u009f]/u.test(value);
const boundedText = (value: unknown, limit: number): value is string => typeof value === 'string' && value.length > 0 && value.length <= limit && byteLength(value) <= limit;
const id = (value: unknown): value is string => boundedText(value, MAX_ID_BYTES) && !hasControl(value as string);
const optionalId = (value: unknown) => value === undefined || id(value);
const sequence = (value: unknown) => Number.isSafeInteger(value) && (value as number) >= 1;
const nonNegativeSequence = (value: unknown) => Number.isSafeInteger(value) && (value as number) >= 0;

/** Action and payload must agree: only the editor names a path, only feedback carries prose. */
export function validCommand(value: unknown): value is ReviewCommand {
  if (!plainObject(value) || !onlyKeys(value, ['command_id', 'proposal_id', 'revision', 'digest', 'action', 'path', 'location_id', 'feedback'])) return false;
  if (!id(value.command_id) || !id(value.proposal_id) || !id(value.digest) || !sequence(value.revision)) return false;
  if (!REVIEW_JOURNAL_ACTIONS.includes(value.action as ReviewJournalAction)) return false;
  if (value.action === 'open_editor') {
    if (value.feedback !== undefined) return false;
    const location = value.location_id === undefined || (typeof value.location_id === 'string' && value.location_id.length > 0);
    return location && (value.path === undefined ? value.location_id === undefined : boundedText(value.path, MAX_PATH_BYTES) && !hasControl(value.path));
  }
  if (value.path !== undefined || value.location_id !== undefined) return false;
  if (value.action === 'request_changes') return boundedText(value.feedback, MAX_FEEDBACK_BYTES) && (value.feedback as string).trim() !== '';
  return value.feedback === undefined;
}

function validFeedbackReceipt(value: unknown): value is ReviewFeedbackReceipt {
  if (!plainObject(value) || !onlyKeys(value, ['work_origin_id', 'operation_id', 'receipt_id', 'wake_sequence', 'enrollment_sequence', 'provider_operation_id', 'execution_state', 'execution_stage', 'execution_detail', 'execution_code', 'decision_id', 'outcome_receipt_id'])) return false;
  return id(value.work_origin_id) && id(value.operation_id) && id(value.receipt_id) && sequence(value.wake_sequence) && nonNegativeSequence(value.enrollment_sequence)
    && optionalId(value.provider_operation_id) && optionalId(value.execution_state) && optionalId(value.execution_code)
    && optionalId(value.decision_id) && optionalId(value.outcome_receipt_id)
    && (value.execution_stage === undefined || FEEDBACK_STAGES.includes(value.execution_stage as string))
    && (value.execution_detail === undefined || boundedText(value.execution_detail, MAX_PATH_BYTES));
}

/** A receipt is only retained when it names this exact command, proposal and action. */
export function validReceipt(value: unknown, command: ReviewCommand): value is ReviewActionReceipt {
  if (!plainObject(value) || !onlyKeys(value, ['feedback', 'repository_results', 'task_id', 'command_id', 'proposal_id', 'action', 'state', 'commit', 'error'])) return false;
  return id(value.task_id) && value.command_id === command.command_id && value.proposal_id === command.proposal_id && value.action === command.action
    && RECEIPT_STATES.includes(value.state as string) && optionalId(value.commit)
    && (value.error === undefined || boundedText(value.error, MAX_PATH_BYTES))
    && (value.repository_results === undefined || validReviewRepositoryResults(value.repository_results))
    && (value.feedback === undefined || (command.action === 'request_changes' && validFeedbackReceipt(value.feedback)));
}

export function validEntry(value: unknown, principal: string): value is ReviewJournalEntry {
  if (!plainObject(value) || !onlyKeys(value, ['schema_version', 'principal_id', 'run_id', 'proposal_id', 'revision', 'digest', 'action', 'command', 'receipt'])) return false;
  if (value.schema_version !== REVIEW_JOURNAL_SCHEMA || value.principal_id !== principal || !id(value.run_id) || !validCommand(value.command)) return false;
  const command = value.command;
  return value.proposal_id === command.proposal_id && value.revision === command.revision && value.digest === command.digest && value.action === command.action
    && (value.receipt === undefined || validReceipt(value.receipt, command));
}

/** Decode one stored record. Returns null for anything that is not exactly a valid entry. */
export function decodeEntry(raw: string, principal: string): ReviewJournalEntry | null {
  if (raw.length > MAX_RECORD_BYTES || byteLength(raw) > MAX_RECORD_BYTES) return null;
  let value: unknown;
  try { value = JSON.parse(raw); } catch { return null; }
  return validEntry(value, principal) ? value : null;
}

/** Canonical field order so save/read-back can compare exact strings. */
export function encodeEntry(entry: ReviewJournalEntry): string {
  const c = entry.command;
  const command: ReviewCommand = { command_id: c.command_id, proposal_id: c.proposal_id, revision: c.revision, digest: c.digest, action: c.action,
    ...(c.path === undefined ? {} : { path: c.path }), ...(c.location_id === undefined ? {} : { location_id: c.location_id }), ...(c.feedback === undefined ? {} : { feedback: c.feedback }) };
  return JSON.stringify({ schema_version: REVIEW_JOURNAL_SCHEMA, principal_id: entry.principal_id, run_id: entry.run_id, proposal_id: command.proposal_id,
    revision: command.revision, digest: command.digest, action: command.action, command, ...(entry.receipt === undefined ? {} : { receipt: entry.receipt }) });
}

export const sameCommand = (left: ReviewCommand, right: ReviewCommand): boolean =>
  left.command_id === right.command_id && left.proposal_id === right.proposal_id && left.revision === right.revision && left.digest === right.digest
  && left.action === right.action && left.path === right.path && left.location_id === right.location_id && left.feedback === right.feedback;

/** A verified receipt settles the local retry record unless the host itself reported uncertainty. */
export const isUnresolved = (entry: ReviewJournalEntry): boolean => entry.receipt === undefined || entry.receipt.state === 'uncertain';
