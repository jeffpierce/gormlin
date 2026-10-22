import type { ClientRequest } from './clientRequests';
import { Schema } from './schemaNames';

export interface ContextStatusRequest {
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly conversation_id: string;
}
export interface ContextCoordinate {
  readonly conversation_id: string; readonly standing_agent_id: string;
  readonly head_id: string; readonly generation: number;
}
export interface ContextCheckpointStatus {
  readonly id: string; readonly covered_generation: number; readonly covered_working_sequence: number;
  readonly estimated_tokens_before: number; readonly estimated_tokens_after: number; readonly created_at: string;
}
export interface ContextRolloverStatus {
  readonly command_id: string; readonly phase: string; readonly cause?: string;
  readonly predecessor: ContextCoordinate; readonly successor?: ContextCoordinate;
  readonly session_memory_ref?: string; readonly handoff_memory_ref?: string;
}
export interface ContextStatusReply {
  readonly checkpoint?: ContextCheckpointStatus; readonly rollover?: ContextRolloverStatus;
  readonly predecessor_rollover?: ContextRolloverStatus;
  readonly native_checkpoint?: NativeContextCheckpointStatus;
}

export interface NativeContextCheckpointStatus {
  readonly id: string; readonly generation: number; readonly provider_session_id: string;
  readonly provider_turn_id: string; readonly item_id: string; readonly observed_at: string;
}

function object(value: unknown, name: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${name}.`);
  return value as Record<string, unknown>;
}
function integer(value: unknown): value is number { return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0; }
function coordinate(value: unknown): value is ContextCoordinate {
  const row = object(value, 'context conversation coordinate');
  return ['conversation_id', 'standing_agent_id', 'head_id'].every((key) => typeof row[key] === 'string' && row[key] !== '') && integer(row.generation);
}
function parseRollover(value: unknown, label: string): ContextRolloverStatus {
  const item = object(value, label);
  if (Object.keys(item).some((key) => !['command_id','phase','cause','predecessor','successor','session_memory_ref','handoff_memory_ref'].includes(key)) ||
    typeof item.command_id !== 'string' || typeof item.phase !== 'string' || !coordinate(item.predecessor) ||
    (item.successor !== undefined && !coordinate(item.successor)) ||
    ['cause','session_memory_ref','handoff_memory_ref'].some((key) => item[key] !== undefined && typeof item[key] !== 'string')) throw new Error(`Malformed ${label} metadata.`);
  return item as unknown as ContextRolloverStatus;
}

function parse(value: unknown): ContextStatusReply {
  const row = object(value, 'context status');
  if (Object.keys(row).some((key) => !['checkpoint', 'rollover', 'predecessor_rollover', 'native_checkpoint'].includes(key))) throw new Error('Context status contains an unapproved field.');
  let checkpoint: ContextCheckpointStatus | undefined;
  if (row.checkpoint !== undefined && row.checkpoint !== null) {
    const item = object(row.checkpoint, 'context checkpoint');
    if (Object.keys(item).some((key) => !['id','covered_generation','covered_working_sequence','estimated_tokens_before','estimated_tokens_after','created_at'].includes(key)) ||
      typeof item.id !== 'string' || !integer(item.covered_generation) || !integer(item.covered_working_sequence) ||
      !integer(item.estimated_tokens_before) || !integer(item.estimated_tokens_after) || typeof item.created_at !== 'string') throw new Error('Malformed context checkpoint metadata.');
    checkpoint = item as unknown as ContextCheckpointStatus;
  }
  let rollover: ContextRolloverStatus | undefined;
  if (row.rollover !== undefined && row.rollover !== null) rollover = parseRollover(row.rollover, 'context handoff');
  let predecessorRollover: ContextRolloverStatus | undefined;
  if (row.predecessor_rollover !== undefined && row.predecessor_rollover !== null) predecessorRollover = parseRollover(row.predecessor_rollover, 'context predecessor handoff');
  let nativeCheckpoint: NativeContextCheckpointStatus | undefined;
  if (row.native_checkpoint !== undefined && row.native_checkpoint !== null) {
    const item = object(row.native_checkpoint, 'native context checkpoint');
    if (Object.keys(item).some((key) => !['id','generation','provider_session_id','provider_turn_id','item_id','observed_at'].includes(key)) ||
      !integer(item.generation) || ['id','provider_session_id','provider_turn_id','item_id','observed_at'].some((key) => typeof item[key] !== 'string' || item[key] === '')) throw new Error('Malformed native compaction metadata.');
    nativeCheckpoint = item as unknown as NativeContextCheckpointStatus;
  }
  return { checkpoint, native_checkpoint: nativeCheckpoint, rollover, predecessor_rollover: predecessorRollover };
}

export function contextStatusRequests(request: ClientRequest) {
	return { readContextStatus: (target: ContextStatusRequest) => request('query', Schema.ContextStatus, { ...target }, [Schema.ContextStatus]).then(parse) };
}
