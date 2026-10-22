import { Schema } from './schemaNames';
import type { ChildResultNavigation, ChildResultNavigationRequest, ChildResultObservation } from './childResultWire';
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
export interface ChildResultClient {
  readonly readChildResultObservation: (resultId: string) => Promise<ChildResultObservation>;
  readonly readChildResultNavigation: (request: ChildResultNavigationRequest) => Promise<ChildResultNavigation>;
}
export function childResultRequests(request: Request): ChildResultClient {
  return {
    readChildResultObservation: (resultId) => request('query', Schema.ChildResultObservation, { result_id: id(resultId) }, [Schema.ChildResultObservation]).then((value) => observation(value, resultId)),
    readChildResultNavigation: (payload) => {
      const frozen = { result_id: id(payload.result_id), parent_conversation_id: id(payload.parent_conversation_id), parent_message_id: id(payload.parent_message_id) };
      return request('query', Schema.ChildResultNavigation, frozen, [Schema.ChildResultNavigation]).then((value) => navigation(value, frozen));
    },
  };
}
