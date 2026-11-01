import { WORKER_ROSTER_SCHEMA, type WorkerRosterClient, type WorkerRosterPage, type WorkerRosterRow } from './workerRosterWire';
import type { ClientRequest } from './clientRequests';
import { providerRouteWait } from './globalWorkRequests';

function parse(value: unknown): WorkerRosterPage {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('Malformed spawned worker roster.');
  const page = value as Record<string, unknown>;
  if (!Array.isArray(page.rows) || page.rows.length > 50 || typeof page.available !== 'boolean' || typeof page.observed_at !== 'string') throw new Error('Malformed spawned worker roster page.');
  const optionalString = (row: Record<string, unknown>, key: string): boolean => row[key] === undefined || typeof row[key] === 'string';
  const states: readonly string[] = ['unavailable', 'admitted', 'queued', 'running', 'operator_wait', 'cancelling', 'completed', 'failed', 'cancelled', 'held', 'interrupted'];
  const rows: WorkerRosterRow[] = [];
  for (const row of page.rows) {
    if (!row || typeof row !== 'object' || Array.isArray(row)) throw new Error('Malformed spawned worker row.');
    const item = row as Record<string, unknown>;
    for (const key of ['work_origin_id','admission_operation_id','conversation_id','standing_agent_id','parent_conversation_id','root_conversation_id','title','reason','created_at']) if (typeof item[key] !== 'string') throw new Error('Malformed spawned worker identity.');
    if (!Number.isSafeInteger(item.metadata_revision) || (item.metadata_revision as number) < 1) throw new Error('Malformed spawned worker metadata revision.');
    if (typeof item.state !== 'string' || !states.includes(item.state) ||
      !['operation_id', 'requested_model', 'actual_model', 'accepted_at', 'finished_at', 'rollover_command_id'].every((key) => optionalString(item, key)) ||
      (item.invocation_sequence !== undefined && (!Number.isSafeInteger(item.invocation_sequence) || (item.invocation_sequence as number) < 1)) ||
      (item.rollover_pending !== undefined && typeof item.rollover_pending !== 'boolean')) throw new Error('Malformed spawned worker state.');
    let currentTarget: WorkerRosterRow['current_target'];
    if (item.current_target !== undefined) {
      if (!item.current_target || typeof item.current_target !== 'object' || Array.isArray(item.current_target)) throw new Error('Malformed spawned worker current target.');
      const target = item.current_target as Record<string, unknown>;
      if (typeof target.conversation_id !== 'string' || typeof target.standing_agent_id !== 'string' || typeof target.head_id !== 'string' || !Number.isSafeInteger(target.generation) || (target.generation as number) < 0) throw new Error('Malformed spawned worker current target.');
      currentTarget = { conversation_id: target.conversation_id, standing_agent_id: target.standing_agent_id, head_id: target.head_id, generation: target.generation as number };
    }
    let upstream: WorkerRosterRow['upstream'];
    if (item.upstream !== undefined) {
      if (!item.upstream || typeof item.upstream !== 'object' || Array.isArray(item.upstream)) throw new Error('Malformed spawned worker upstream identity.');
      const source = item.upstream as Record<string, unknown>;
      if (typeof source.run_id !== 'string' || typeof source.task_id !== 'string' || typeof source.attempt_id !== 'string') throw new Error('Malformed spawned worker upstream identity.');
      upstream = { run_id: source.run_id, task_id: source.task_id, attempt_id: source.attempt_id };
    }
    const error = rosterError(item.error);
    const providerWait = item.state === 'running' ? providerRouteWait(item.provider_wait) : undefined;
    rows.push({ work_origin_id: item.work_origin_id as string, admission_operation_id: item.admission_operation_id as string,
      conversation_id: item.conversation_id as string, standing_agent_id: item.standing_agent_id as string,
      parent_conversation_id: item.parent_conversation_id as string, root_conversation_id: item.root_conversation_id as string,
      title: item.title as string, metadata_revision: item.metadata_revision as number, reason: item.reason as string, created_at: item.created_at as string, state: item.state as WorkerRosterRow['state'],
      ...(currentTarget ? { current_target: currentTarget } : {}),
      ...(typeof item.invocation_sequence === 'number' ? { invocation_sequence: item.invocation_sequence } : {}),
      ...(typeof item.rollover_pending === 'boolean' ? { rollover_pending: item.rollover_pending } : {}),
      ...(typeof item.rollover_command_id === 'string' ? { rollover_command_id: item.rollover_command_id } : {}),
      ...(typeof item.operation_id === 'string' ? { operation_id: item.operation_id } : {}),
      ...(typeof item.requested_model === 'string' ? { requested_model: item.requested_model } : {}),
      ...(typeof item.actual_model === 'string' ? { actual_model: item.actual_model } : {}),
      ...(typeof item.accepted_at === 'string' ? { accepted_at: item.accepted_at } : {}),
      ...(typeof item.finished_at === 'string' ? { finished_at: item.finished_at } : {}), ...(error ? { error } : {}), ...(upstream ? { upstream } : {}),
      ...(providerWait ? { provider_wait: providerWait } : {}) });
  }
  if (!optionalString(page, 'next_cursor')) throw new Error('Malformed spawned worker continuation cursor.');
  return { rows, available: page.available, observed_at: page.observed_at,
    ...(typeof page.next_cursor === 'string' ? { next_cursor: page.next_cursor } : {}) };
}

function rosterError(value: unknown): WorkerRosterRow['error'] {
  if (value === undefined || value === null) return undefined;
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('Malformed retained worker error.');
  const error = value as Record<string, unknown>;
  const fields = ['code', 'phase', 'retryability', 'fallback', 'resumption', 'presentation', 'message'];
  if (!fields.every((key) => typeof error[key] === 'string')) throw new Error('Malformed retained worker error.');
  const cause = error.underlying_cause;
  if (!cause || typeof cause !== 'object' || Array.isArray(cause)) throw new Error('Malformed retained worker error cause.');
  const underlying = cause as Record<string, unknown>;
  if (!['source', 'type', 'message'].every((key) => typeof underlying[key] === 'string') ||
    !['provider_status', 'provider_request_id'].every((key) => underlying[key] === undefined || typeof underlying[key] === 'string') ||
    (underlying.retry_after_ms !== undefined && (!Number.isSafeInteger(underlying.retry_after_ms) || (underlying.retry_after_ms as number) < 0)) ||
    (underlying.cause_chain !== undefined && (!Array.isArray(underlying.cause_chain) || !underlying.cause_chain.every((x) => typeof x === 'string')))) {
    throw new Error('Malformed retained worker error cause.');
  }
  if (error.cause_type !== undefined && typeof error.cause_type !== 'string') throw new Error('Malformed retained worker error classification.');
  return { code: error.code as string, phase: error.phase as string, retryability: error.retryability as string,
    fallback: error.fallback as string, resumption: error.resumption as string, presentation: error.presentation as string,
    message: error.message as string, ...(typeof error.cause_type === 'string' ? { cause_type: error.cause_type } : {}),
    underlying_cause: { source: underlying.source as string, type: underlying.type as string,
      message: underlying.message as string, ...(typeof underlying.provider_status === 'string' ? { provider_status: underlying.provider_status } : {}),
      ...(typeof underlying.provider_request_id === 'string' ? { provider_request_id: underlying.provider_request_id } : {}),
      ...(typeof underlying.retry_after_ms === 'number' ? { retry_after_ms: underlying.retry_after_ms } : {}),
      ...(Array.isArray(underlying.cause_chain) ? { cause_chain: underlying.cause_chain as string[] } : {}) } };
}

export function workerRosterRequests(request: ClientRequest): WorkerRosterClient {
  return {
    readWorkerRoster: async (cursor, parentConversationId) => parse(await request('query', WORKER_ROSTER_SCHEMA, {
      limit: 30, ...(cursor ? { cursor } : {}), ...(parentConversationId ? { parent_conversation_id: parentConversationId } : {}),
    }, [WORKER_ROSTER_SCHEMA], 10_000)),
    stopChild: async (workOriginId, operationId) => {
      const value = await request('command', WORKER_ROSTER_SCHEMA, { action: 'stop', work_origin_id: workOriginId, ...(operationId ? { operation_id: operationId } : {}) }, [WORKER_ROSTER_SCHEMA], 60_000);
      if (!value || typeof value !== 'object' || Array.isArray(value) || typeof (value as Record<string, unknown>).disposition !== 'string') throw new Error('Malformed child stop reply.');
      const reply = value as Record<string, unknown>;
      if (reply.operation_id !== undefined && typeof reply.operation_id !== 'string') throw new Error('Malformed child stop operation identity.');
      if (reply.cancel_outcome !== undefined && !['cancelled_before_start','completed_before_cancel','effect_unobserved','not_found'].includes(String(reply.cancel_outcome))) throw new Error('Malformed child stop outcome.');
      return { disposition: reply.disposition as string, ...(typeof reply.cancel_outcome === 'string' ? { cancel_outcome: reply.cancel_outcome } : {}) };
    },
  };
}
