import { Schema } from './schemaNames';
import type { ComputerUseState, ComputerUseStatusReply } from './computerUseWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;

function record(value: unknown): ObjectValue | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : null;
}

function stateOf(value: unknown): ComputerUseState {
  const row = record(value);
  const owner = row === null ? null : record(row.owner);
  if (row === null || owner === null || row.schema_version !== Schema.ComputerUse
    || typeof row.supported !== 'boolean' || typeof row.generation !== 'number'
    || !['idle', 'active', 'stopping', 'stopped', 'failed'].includes(String(row.status))
    || !['', 'automation', 'pointer'].includes(String(row.mode))
    || typeof owner.operation_id !== 'string' || typeof owner.conversation_id !== 'string'
    || typeof owner.agent_id !== 'string' || typeof row.action_count !== 'number'
    || typeof row.can_stop !== 'boolean' || typeof row.updated_at !== 'string') {
    throw new Error('The computer-use status reply is incomplete.');
  }
  return row as unknown as ComputerUseState;
}

function statusReply(value: unknown): ComputerUseStatusReply {
  const row = record(value);
  if (row === null || row.schema_version !== Schema.ComputerUse) throw new Error('The host returned an unexpected computer-use schema.');
  return { schema_version: Schema.ComputerUse, state: stateOf(row.state) };
}

export function computerUseRequests(request: Request) {
  return {
    computerUseStatus(): Promise<ComputerUseState> {
      return request('query', Schema.ComputerUse, { action: 'status' }, [Schema.ComputerUse], 10_000)
        .then((reply) => statusReply(reply).state);
    },
    computerUseStop(): Promise<ComputerUseState> {
      if (typeof globalThis.crypto?.randomUUID !== 'function') return Promise.reject(new Error('Cannot stop computer use: crypto.randomUUID is unavailable.'));
      return request('command', Schema.ComputerUse, { action: 'stop', command_id: globalThis.crypto.randomUUID() }, [Schema.ComputerUse], 10_000)
        .then((reply) => statusReply(reply).state);
    },
  };
}
