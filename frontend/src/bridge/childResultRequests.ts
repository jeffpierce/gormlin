import { Schema } from './schemaNames';
import type { ChildResultCaptureRefusal, ChildResultCaptureRefusalPage, ChildResultNavigation, ChildResultNavigationRequest, ChildResultObservation } from './childResultWire';
import type { DAGConversationCoordinate } from './dagWire';
type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
const object = (value: unknown): Record<string, unknown> => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed child-result reply.');
  return value as Record<string, unknown>;
};
const id = (value: unknown): string => {
  if (typeof value !== 'string' || !value.trim() || value.length > 512) throw new Error('Child-result identity is missing or invalid.');
  return value;
};
function coordinate(value: unknown): DAGConversationCoordinate {
  const row = object(value);
  if (typeof row.generation !== 'number' || !Number.isSafeInteger(row.generation) || row.generation < 0) throw new Error('Child-result generation is invalid.');
  return { conversation_id: id(row.conversation_id), standing_agent_id: id(row.standing_agent_id), head_id: id(row.head_id), generation: row.generation };
}
function observation(value: unknown, resultId: string): ChildResultObservation {
  const row = object(value); const source = object(row.source);
  if (row.schema_version !== 'gormlin.work.child-result.v1' || id(row.result_id) !== resultId || !['completed', 'failed', 'cancelled', 'held', 'uncertain'].includes(String(row.outcome))) throw new Error('The child-result reply does not match the requested result.');
  return { ...row, schema_version: 'gormlin.work.child-result.v1', result_id: resultId,
    receipt_id: id(row.receipt_id), child_work_origin_id: id(row.child_work_origin_id), child: coordinate(row.child), parent: coordinate(row.parent),
    source: { ...source, kind: id(source.kind), operation_id: id(source.operation_id), receipt_id: id(source.receipt_id) },
    outcome: row.outcome as ChildResultObservation['outcome'] };
}
function navigation(value: unknown, request: ChildResultNavigationRequest): ChildResultNavigation {
  const row = object(value); const child = coordinate(row.child); const parent = coordinate(row.parent); const publication = object(row.publication);
  if (row.schema_version !== Schema.ChildResultNavigation || id(row.result_id) !== request.result_id || id(row.parent_message_id) !== request.parent_message_id || parent.conversation_id !== request.parent_conversation_id || publication.schema_version !== 'gormlin.work.child-result-publication.v1' || publication.result_id !== request.result_id || publication.result_receipt_id !== row.result_receipt_id) throw new Error('The navigation reply does not match this parent message and child result.');
  id(publication.receipt_id);
  return { schema_version: Schema.ChildResultNavigation, result_id: request.result_id, result_receipt_id: id(row.result_receipt_id),
    child_work_origin_id: id(row.child_work_origin_id), child, parent, parent_message_id: request.parent_message_id,
    source_operation_id: id(row.source_operation_id), source_receipt_id: id(row.source_receipt_id), publication,
    ...(row.original_operation_id === undefined ? {} : { original_operation_id: id(row.original_operation_id) }) };
}
function refusalPage(value: unknown, parentConversationId: string, afterSequence: number): ChildResultCaptureRefusalPage {
  const page = object(value);
  if (page.schema_version !== Schema.ChildResultCaptureRefusals || typeof page.through_sequence !== 'number' ||
      !Number.isSafeInteger(page.through_sequence) || page.through_sequence < afterSequence || typeof page.has_more !== 'boolean' || !Array.isArray(page.refusals)) {
    throw new Error('The child result capture status page is malformed.');
  }
  let sequence = afterSequence;
  const refusals: ChildResultCaptureRefusal[] = page.refusals.map((value) => {
    const row = object(value); const child = coordinate(row.child); const parent = coordinate(row.parent); const source = object(row.source);
    if (row.schema_version !== Schema.ChildResultCaptureRefusals || row.parent_conversation_id !== parentConversationId ||
        parent.conversation_id !== parentConversationId || typeof row.sequence !== 'number' || !Number.isSafeInteger(row.sequence) ||
        row.sequence <= sequence || row.decision !== 'refused_terminal' || row.code !== 'ERR-PROTOCOL-UNQUALIFIED' ||
        typeof row.cause_type !== 'string' || !row.cause_type || row.cause_type.length > 256 || typeof row.cause !== 'string' ||
        !row.cause || row.cause.length > 512 || typeof row.created_at !== 'string') throw new Error('A child result capture refusal does not match this conversation.');
    sequence = row.sequence;
    return { schema_version: Schema.ChildResultCaptureRefusals, refusal_id: id(row.refusal_id), command_id: id(row.command_id),
      sequence, child_work_origin_id: id(row.child_work_origin_id), parent_conversation_id: parentConversationId, child, parent,
      source: { ...source, kind: id(source.kind), operation_id: id(source.operation_id), receipt_id: id(source.receipt_id) },
      decision: 'refused_terminal', code: 'ERR-PROTOCOL-UNQUALIFIED', cause_type: row.cause_type, cause: row.cause, created_at: row.created_at };
  });
  if (page.through_sequence !== sequence) throw new Error('The child result capture status cursor is inconsistent.');
  return { schema_version: Schema.ChildResultCaptureRefusals, refusals, through_sequence: page.through_sequence, has_more: page.has_more };
}
export interface ChildResultClient {
  readonly readChildResultObservation: (resultId: string) => Promise<ChildResultObservation>;
  readonly readChildResultNavigation: (request: ChildResultNavigationRequest) => Promise<ChildResultNavigation>;
  readonly readChildResultCaptureRefusals: (parentConversationId: string, afterSequence?: number, limit?: number) => Promise<ChildResultCaptureRefusalPage>;
}
export function childResultRequests(request: Request): ChildResultClient {
  return {
    readChildResultObservation: (resultId) => request('query', Schema.ChildResultObservation, { result_id: id(resultId) }, [Schema.ChildResultObservation]).then((value) => observation(value, resultId)),
    readChildResultNavigation: (payload) => {
      const frozen = { result_id: id(payload.result_id), parent_conversation_id: id(payload.parent_conversation_id), parent_message_id: id(payload.parent_message_id) };
      return request('query', Schema.ChildResultNavigation, frozen, [Schema.ChildResultNavigation]).then((value) => navigation(value, frozen));
    },
    readChildResultCaptureRefusals: (parentConversationId, afterSequence = 0, limit = 100) => {
      const conversationId = id(parentConversationId);
      if (!Number.isSafeInteger(afterSequence) || afterSequence < 0 || !Number.isInteger(limit) || limit < 1 || limit > 100) throw new Error('The child result capture status page request is invalid.');
      return request('query', Schema.ChildResultCaptureRefusals, { parent_conversation_id: conversationId, after_sequence: afterSequence, limit }, [Schema.ChildResultCaptureRefusals])
        .then((value) => refusalPage(value, conversationId, afterSequence));
    },
  };
}
