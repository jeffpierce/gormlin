import type { HostClient } from './client';
import type { RequestObservation } from './clientTypes';
import { isObject } from './clientTypes';
import { Schema } from './schemas';
import { DAGLogExportSchema } from './generated/dag.gen';
import type { RecoveryContext, ReconnectOptions } from './reconnectController';
import { ReconnectFailure } from './reconnectController';
import type { ConversationFrame } from './generated/conversation.gen';
import { SchemaJobsCancel, type JobTarget } from './generated/jobs.gen';
import type { ConversationJournal } from '../shell/useConversationJournal';
import type { TabEffectGuard, DesiredTabSnapshot } from '../shell/conversationTabRecovery';
import { sameAttachment } from '../shell/conversationControllerState';

export type ReconciliationCause = 'accepted' | 'receipt-observed' | 'identity-missing'
  | 'attachment-unavailable' | 'host-incarnation-unknown' | 'host-restarted'
  | 'evidence-missing' | 'evidence-ambiguous' | 'reader-unavailable'
  | 'transcript-identity-unqualified' | 'read-failed' | 'storage-failed';
/** Identity-only notice. original is opaque retained evidence: NEVER render/log it. */
export interface ReconciliationNotice {
  readonly request: RequestObservation;
  readonly epoch: number;
  readonly cause: ReconciliationCause;
  readonly operationId?: string;
  readonly original?: unknown;
}
export interface ReconciliationDependencies {
  readonly client: HostClient;
  readonly journal: Pick<ConversationJournal, 'current' | 'hydrateGuarded'>;
  captureTabGuard(): TabEffectGuard;
  desiredTabs(): DesiredTabSnapshot;
  /** B10 can display uncertainty; B12 retains original errors without logging bodies. */
  report(notice: ReconciliationNotice): void;
  /** Exact original Jobs cancel target retained by the caller, never selected job. */
  jobTarget?(request: RequestObservation): JobTarget | undefined;
  /** Original Board log-export run, never current selection. */
  dagRunId?(request: RequestObservation): string | undefined;
}

export const reconciliationReaderLimitations = Object.freeze({
  transcript: 'transcriptToSeam hardcodes FirstMessageGeneration and leaves ReceiptID empty; even Response is insufficient exact-generation proof.',
  dispatch: 'DispatchStateView has command_id and operation_id but no message identity; require a matching accepted frame.',
  jobs: 'jobsActions reads exact cancel receipts but requires original job_id/job_attempt_id, absent from RequestObservation. Supply jobTarget or retain uncertainty.',
  board: 'queryDAG exposes the latest log_export receipt for an exact run, but no general command-keyed mutation lookup. Supply dagRunId; overwritten/missing receipts remain uncertain.',
  admin: 'readConfig returns values/revision, not command-keyed apply receipts; never replay applyConfig to obtain a receipt.',
});

/**
 * B12 supplies the ONE stable client and B09b journal/tab hooks, then assigns this
 * callback to createReconnectController.reconcileRequests. No new authority,
 * promise settlement, sends, draft writes, subscriptions or disposal ownership.
 * B10 reads client.unresolvedRequests()/requestBookmarks.subscribe plus report.
 * Hydration/ack stay with B09b; historical frame pages here are read-only evidence.
 * Current transcript reader cannot qualify the permitted first-generation fallback.
 */
export function createReconcileRequests(deps: ReconciliationDependencies): ReconnectOptions['reconcileRequests'] {
  return async (epoch, context) => {
    const check = () => {
      if (epoch !== context.epoch || context.signal.aborted || !context.isCurrent())
        throw new ReconnectFailure('transient', 'The connection changed while checking pending requests.');
    };
    check();
    const storageFailure = deps.client.requestBookmarks.failure();
    if (storageFailure) console.warn('host.reconciliation.storage_failed', { epoch, cause: 'storage-unavailable' });
    for (const request of deps.client.unresolvedRequests()) {
      check();
      // Another exact live reply may already have resolved this snapshot entry.
      if (!deps.client.unresolvedRequests().some(r => r.correlation_id === request.correlation_id)) continue;
      const report = (cause: ReconciliationCause, operationId?: string, original?: unknown) => {
        check();
        deps.report({ request, epoch, cause, operationId, original });
        check();
      };
      let resolving = false;
      try {
        if (!request.command_id) { report('identity-missing'); continue; }
        const evidence = request.schema_version === Schema.MessageSend
          ? await messageEvidence(deps, request, context, check)
          : request.schema_version === SchemaJobsCancel
            ? await jobEvidence(deps, request, check)
            : request.schema_version === DAGLogExportSchema
              ? await boardEvidence(deps, request, check)
              : { cause: 'reader-unavailable' as const };
        check();
        if (!evidence.operationId && !evidence.receiptId) { report(evidence.cause); continue; }
        // Resolution acknowledges observed acceptance, never successful completion.
        resolving = true;
        check();
        deps.client.requestBookmarks.resolve(request.correlation_id,
          evidence.operationId ? { delivery: 'accepted', operation_id: evidence.operationId }
            : { delivery: 'replied' });
        resolving = false;
        report(evidence.cause, evidence.operationId);
      } catch (original) {
        check();
        report(resolving ? 'storage-failed' : 'read-failed', undefined, original);
        // Retained in-memory evidence remains usable when browser storage fails.
      }
    }
  };
}

type Evidence = { cause: ReconciliationCause; operationId?: string; receiptId?: string };
async function messageEvidence(deps: ReconciliationDependencies, request: RequestObservation,
  context: RecoveryContext, check: () => void): Promise<Evidence> {
  const id = request.conversation_id;
  if (!id || !request.message_id || !Number.isSafeInteger(request.message_generation)
    || request.message_generation! < 1) return { cause: 'identity-missing' };
  // Frame and dispatch books are process-local. Never compare cursors across hosts.
  if (!request.host_incarnation) return { cause: 'host-incarnation-unknown' };
  if (request.host_incarnation !== context.hostIncarnation) return { cause: 'host-restarted' };
  if (!deps.desiredTabs().ids.includes(id)) return { cause: 'attachment-unavailable' };
  const tab = deps.captureTabGuard();
  const attachment = deps.journal.current.current[id]?.attachment;
  if (!attachment) return { cause: 'attachment-unavailable' };
  const guard: TabEffectGuard = {
    ...tab,
    isCurrent: () => tab.isCurrent() && context.isCurrent() && !context.signal.aborted
      && deps.desiredTabs().ids.includes(id)
      && sameAttachment(deps.journal.current.current[id]?.attachment ?? null, attachment),
    check() {
      check(); tab.check();
      if (!this.isCurrent()) throw new ReconnectFailure('transient', 'The conversation changed while checking the pending message.');
    },
  };
  guard.check();
  await deps.journal.hydrateGuarded(id, guard);
  guard.check();
  const current = deps.journal.current.current[id];
  const operations = new Set<string>();
  let ambiguous = false;
  const observe = (frames: readonly ConversationFrame[]) => {
    for (const frame of frames) {
      if (frame.conversation_id !== id
        || (frame.schema_version !== Schema.MessageAccepted && frame.schema_version !== Schema.MessageResult)) continue;
      const outer: unknown = frame.payload;
      const body = isObject(outer) && isObject(outer.payload) ? outer.payload : outer;
      if (!isObject(body)) continue;
      const result = frame.schema_version === Schema.MessageResult;
      const causal = isObject(body.causal) ? body.causal : undefined;
      if ((result ? causal?.command_id : body.command_id) !== request.command_id) continue;
      if (body.conversation_id !== id || body.message_id !== request.message_id
        || body.message_generation !== request.message_generation || !frame.operation_id
        || body.operation_id !== frame.operation_id
        || (result ? !body.receipt_id || causal?.conversation_id !== id
          || causal?.message_id !== request.message_id || causal?.message_generation !== request.message_generation
          : body.state !== 'accepted')) {
        ambiguous = true; continue;
      }
      operations.add(frame.operation_id); // Host's ID, never request.operation_id.
    }
  };
  // Journal owns hydrate pending-frame ingestion and its existing reducers.
  observe(current.frameLog);
  let after = request.frame_cursor ?? 0;
  if (!Number.isSafeInteger(after) || after < 0) throw new Error('Invalid pre-send frame cursor.');
  for (;;) {
    guard.check();
    const page = await deps.client.conversationFrames({ conversation_id: id,
      attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision,
      after_sequence: after, limit: 100 });
    guard.check();
    if (!sameAttachment(page.attachment, attachment) || page.attachment.conversation_id !== id
      || !Number.isSafeInteger(page.through_sequence) || page.through_sequence < after
      || page.has_more && page.through_sequence <= after || page.frames.length > 100
      || page.frames.some(f => f.conversation_id !== id || !Number.isSafeInteger(f.conversation_sequence)
        || f.conversation_sequence <= after || f.conversation_sequence > page.through_sequence))
      throw new Error('The host returned an invalid page of conversation events.');
    observe(page.frames);
    after = page.through_sequence;
    if (!page.has_more) break;
  }
  guard.check();
  // Active dispatch can corroborate the command, but cannot supply message identity.
  for (const dispatch of current.dispatches) {
    if (dispatch.command_id === request.command_id && operations.size
      && !operations.has(dispatch.operation_id)) ambiguous = true;
  }
  if (ambiguous || operations.size > 1) return { cause: 'evidence-ambiguous' };
  if (operations.size === 1) return { cause: 'accepted', operationId: [...operations][0] };
  // Do not call loadTranscript and pretend its synthetic generation is evidence.
  return { cause: 'transcript-identity-unqualified' };
}

async function boardEvidence(deps: ReconciliationDependencies, request: RequestObservation,
  check: () => void): Promise<Evidence> {
  const runId = deps.dagRunId?.(request);
  if (!runId) return { cause: 'identity-missing' };
  check();
  const snapshot = await deps.client.queryDAG({ run_id: runId });
  check();
  const receipt = snapshot.run?.log_export;
  if (snapshot.run?.run_id !== runId || !receipt) return { cause: 'evidence-missing' };
  if (receipt.command_id !== request.command_id) return { cause: 'evidence-missing' };
  if (receipt.run_id !== runId || !receipt.receipt_id) return { cause: 'evidence-ambiguous' };
  return { cause: 'receipt-observed', receiptId: receipt.receipt_id };
}

async function jobEvidence(deps: ReconciliationDependencies, request: RequestObservation,
  check: () => void): Promise<Evidence> {
  const target = deps.jobTarget?.(request);
  if (!target?.job_id || !target.job_attempt_id) return { cause: 'identity-missing' };
  const operations = new Set<string>();
  const cursors = new Set<string>();
  let cursor = '';
  for (;;) {
    check();
    const page = await deps.client.jobsActions({ ...target, cursor, limit: 100 });
    check();
    if (page.incomplete_reason) return { cause: 'reader-unavailable' };
    for (const { receipt } of page.actions) {
      if (receipt.command_id !== request.command_id) continue;
      if (receipt.job_id !== target.job_id || receipt.job_attempt_id !== target.job_attempt_id
        || !receipt.receipt_id || !receipt.action_operation_id
        || receipt.replay_identity_uncertainties?.length) return { cause: 'evidence-ambiguous' };
      operations.add(receipt.action_operation_id);
    }
    if (!page.next_cursor) break;
    if (cursors.has(page.next_cursor)) throw new Error('Invalid Jobs receipt cursor.');
    cursors.add(page.next_cursor); cursor = page.next_cursor;
  }
  return operations.size > 1 ? { cause: 'evidence-ambiguous' }
    : operations.size === 1 ? { cause: 'receipt-observed', operationId: [...operations][0] }
      : { cause: 'evidence-missing' };
}
