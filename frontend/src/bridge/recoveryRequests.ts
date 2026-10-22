import { Schema } from './schemas';
import type { RecoveryContinuePayload, RecoveryContinueReply, RecoveryInspectPayload, RecoveryInspectReply } from '../recovery/recoveryWire';
import type { RecoveryPreviewPayload, RecoveryPreviewReply, RecoveryAdoptPayload, RecoveryAdoptReply } from '../recovery/recoveryWire';
import type { RecoveryStopPayload, RecoveryStopReply } from '../recovery/recoveryWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

function object(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function recoveryRequests(request: Request, adopted?: (reply: RecoveryAdoptReply) => void) {
  return {
    async recoveryStop(payload: RecoveryStopPayload): Promise<RecoveryStopReply> {
      const value = await request('command', Schema.RecoveryStop, { ...payload }, [Schema.RecoveryStop], 60_000);
      if (!object(value) || value.command_id !== payload.command_id || value.conversation_id !== payload.conversation_id
        || !['stopped', 'terminal_observed', 'held'].includes(String(value.outcome)) || !object(value.attempt)
        || value.attempt.attempt_operation_id !== payload.attempt_operation_id
        || typeof value.head_id !== 'string' || !Number.isInteger(value.generation)
        || typeof value.interrupt_requested !== 'boolean' || typeof value.interrupt_acknowledged !== 'boolean'
        || typeof value.terminal_notification !== 'boolean') {
        throw new Error('The recovery stop reply is missing the correlated attempt or observed outcome.');
      }
      return value as unknown as RecoveryStopReply;
    },
    async recoveryPreview(payload: RecoveryPreviewPayload): Promise<RecoveryPreviewReply> {
      const value = await request('query', Schema.RecoveryPreview, { ...payload }, [Schema.RecoveryPreview], 45_000);
      if (!object(value) || value.conversation_id !== payload.conversation_id || typeof value.head_id !== 'string'
        || !Number.isInteger(value.generation) || !object(value.attempt)
        || value.attempt.attempt_operation_id !== payload.attempt_operation_id
        || typeof value.snapshot_id !== 'string' || typeof value.projection_complete !== 'boolean'
        || !Array.isArray(value.unsupported_item_types)) {
        throw new Error('The recovered response preview is missing its exact attempt or snapshot identity.');
      }
      return value as unknown as RecoveryPreviewReply;
    },
    async recoveryAdopt(payload: RecoveryAdoptPayload): Promise<RecoveryAdoptReply> {
      const value = await request('command', Schema.RecoveryAdopt, { ...payload }, [Schema.RecoveryAdopt], 45_000);
      if (!object(value) || value.command_id !== payload.command_id || value.conversation_id !== payload.conversation_id
        || (value.outcome !== 'adopted_completed' && value.outcome !== 'held') || !object(value.attempt)
        || value.attempt.attempt_operation_id !== payload.attempt_operation_id
        || typeof value.head_id !== 'string' || !Number.isInteger(value.generation)
        || (value.outcome === 'adopted_completed' && (!value.recovery_operation_id || !value.receipt_id || !value.recovery_event_id))) {
        throw new Error('The recovery save reply is missing the correlated action result.');
      }
      const reply = value as unknown as RecoveryAdoptReply;
      if (reply.outcome === 'adopted_completed') adopted?.(reply);
      return reply;
    },
    async recoveryInspect(payload: RecoveryInspectPayload): Promise<RecoveryInspectReply> {
      const value = await request('query', Schema.RecoveryInspect, { ...payload }, [Schema.RecoveryInspect], 30_000);
      if (!object(value) || typeof value.conversation_id !== 'string' || typeof value.head_id !== 'string'
        || !Number.isInteger(value.generation) || !Array.isArray(value.attempts)) {
        throw new Error('The recovery inspection reply is missing conversation identity or attempts.');
      }
      return value as unknown as RecoveryInspectReply;
    },
    async recoveryContinue(payload: RecoveryContinuePayload): Promise<RecoveryContinueReply> {
      const value = await request('command', Schema.RecoveryContinue, { ...payload }, [Schema.RecoveryContinue], 30_000);
      if (!object(value) || value.command_id !== payload.command_id || value.conversation_id !== payload.conversation_id
        || (value.outcome !== 'continued_saved' && value.outcome !== 'held') || !object(value.attempt)) {
        throw new Error('The recovery continuation reply is missing the correlated action result.');
      }
      return value as unknown as RecoveryContinueReply;
    },
  };
}
