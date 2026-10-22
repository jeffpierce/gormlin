import { Schema } from './schemaNames';
import type { ReviewActionReceipt, ReviewClient, ReviewDiffLine, ReviewFileDiff, ReviewQuery, ReviewReply } from './reviewWire';
import { parseReviewProposal } from './reviewProposalParser';
import { parseReviewRepositoryResults } from './reviewRepositoryResults';
import { isRunSetReview } from './reviewWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
const invalid = (): never => { throw new Error('The host returned an invalid changeset review observation.'); };
const object = (value: unknown): Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : invalid();
const text = (value: unknown, empty = false): string => typeof value === 'string' && (empty || value.length > 0) ? value : invalid();
const count = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : invalid();
const bool = (value: unknown): boolean => typeof value === 'boolean' ? value : invalid();
const list = (value: unknown, maximum: number): readonly unknown[] => Array.isArray(value) && value.length <= maximum ? value : invalid();
const choice = <T extends string>(value: unknown, values: readonly T[]): T => typeof value === 'string' && values.includes(value as T) ? value as T : invalid();

function diff(value: unknown): ReviewFileDiff {
  const row = object(value);
  const lines: ReviewDiffLine[] = list(row.lines, 4_194_304).map((value) => {
    const line = object(value);
    return { kind: choice(line.kind, ['context', 'added', 'removed', 'hunk', 'note']), text: text(line.text, true),
      ...(line.old_line === undefined ? {} : { old_line: count(line.old_line) }),
      ...(line.new_line === undefined ? {} : { new_line: count(line.new_line) }) };
  });
  return { path: text(row.path), ...(row.location_id === undefined ? {} : { location_id: text(row.location_id) }), binary: bool(row.binary), added: count(row.added), removed: count(row.removed), lines };
}

export function reviewRequests(request: Request): ReviewClient {
  return { async reviewQuery(query: ReviewQuery): Promise<ReviewReply> {
    const row = object(await request('query', Schema.ReviewQuery, { ...query }, [Schema.ReviewQuery], 20_000));
    const reply: ReviewReply = { has_more: bool(row.has_more),
      ...(row.next_cursor === undefined ? {} : { next_cursor: text(row.next_cursor) }),
      ...(row.recovery === undefined ? {} : { recovery: recovery(row.recovery) }),
      ...(row.actions === undefined ? {} : { actions: list(row.actions, 20).map(action) }),
      ...(row.proposals === undefined ? {} : { proposals: list(row.proposals, 50).map(parseReviewProposal) }),
      ...(row.proposal === undefined ? {} : { proposal: parseReviewProposal(row.proposal) }),
      ...(row.diff === undefined ? {} : { diff: diff(row.diff) }) };
    if (query.action !== 'list' && (reply.proposal?.proposal_id !== query.proposal_id ||
      (query.action === 'file' && (reply.diff?.path !== query.path || reply.diff.location_id !== query.location_id)))) invalid();
    if (query.action === 'list' && reply.proposals?.some((item) => query.run_id && item.run_id !== query.run_id)) invalid();
    if (query.action === 'list' && reply.has_more && (!reply.next_cursor || !/^[1-9][0-9]*$/.test(reply.next_cursor))) invalid();
    if (reply.proposal && isRunSetReview(reply.proposal)) {
      const captures = reply.proposal.repository_captures;
      const vectors = [...(reply.actions ?? []).flatMap((item) => item.repository_results === undefined ? [] : [item.repository_results]), ...(reply.recovery?.repository_results === undefined ? [] : [reply.recovery.repository_results])];
      if (vectors.some((items) => items.length !== captures.length || items.some((item, index) => item.location_id !== captures[index].location_id || item.repository !== captures[index].repository || item.snapshot_digest !== captures[index].digest))) invalid();
      if (reply.actions?.some((item) => item.commit !== undefined) || reply.recovery?.commit !== undefined) invalid();
    }
    return reply;
  }, async reviewCommand(command) {
    const receipt = action(await request('command', Schema.ReviewCommand, { ...command }, [Schema.ReviewCommand], 20_000));
    if (receipt.command_id !== command.command_id || receipt.proposal_id !== command.proposal_id || receipt.action !== command.action) invalid();
    return receipt;
  } };
}

function action(value: unknown): ReviewActionReceipt {
  const row = object(value);
  return { task_id: text(row.task_id), command_id: text(row.command_id), proposal_id: text(row.proposal_id), action: text(row.action),
    ...(row.repository_results === undefined ? {} : { repository_results: parseReviewRepositoryResults(row.repository_results) }),
    ...(row.feedback === undefined ? {} : { feedback: feedback(row.feedback) }),
    state: choice(row.state, ['queued', 'running', 'ref_pending', 'completed', 'partial', 'failed', 'uncertain', 'launching', 'launched', 'reconciling', 'repairing_index', 'reconciled', 'repairing_revert']),
    ...(row.commit === undefined ? {} : { commit: text(row.commit) }), ...(row.error === undefined ? {} : { error: text(row.error) }) };
}
function feedback(value: unknown): NonNullable<ReviewActionReceipt['feedback']> {
  const row = object(value);
  const wake = count(row.wake_sequence), enrollment = count(row.enrollment_sequence);
  if (wake < 1) invalid();
  return { work_origin_id: text(row.work_origin_id), operation_id: text(row.operation_id), receipt_id: text(row.receipt_id),
    wake_sequence: wake, enrollment_sequence: enrollment,
    ...(row.execution_stage === undefined ? {} : { execution_stage: choice(row.execution_stage, ['queued', 'planned', 'admission', 'dispatch', 'result'] as const) }),
    ...(row.execution_detail === undefined ? {} : { execution_detail: text(row.execution_detail) }),
    ...(row.execution_code === undefined ? {} : { execution_code: text(row.execution_code) }),
    ...(row.decision_id === undefined ? {} : { decision_id: text(row.decision_id) }),
    ...(row.outcome_receipt_id === undefined ? {} : { outcome_receipt_id: text(row.outcome_receipt_id) }),
    ...(row.provider_operation_id === undefined ? {} : { provider_operation_id: text(row.provider_operation_id) }),
    ...(row.execution_state === undefined ? {} : { execution_state: text(row.execution_state) }) };
}
function recovery(value: unknown): NonNullable<ReviewReply['recovery']> {
  const row = object(value);
  return { state: choice(row.state, ['unresolved', 'not_applied', 'landed', 'partially_landed', 'index_repair_available', 'reverted', 'partially_reverted', 'revert_repair_available']), reason: text(row.reason, true),
    ...(row.repository_results === undefined ? {} : { repository_results: parseReviewRepositoryResults(row.repository_results) }),
    ...(row.commit === undefined ? {} : { commit: text(row.commit) }), ...(row.observed_head === undefined ? {} : { observed_head: text(row.observed_head) }) };
}
