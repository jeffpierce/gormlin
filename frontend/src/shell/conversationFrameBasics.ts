import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import type { ComposerOperationState } from './composerTypes';
import { transcriptProvenance } from './transcriptCanonical';
import type { ShellMessage } from './transcriptModel';
import type { TranscriptChronology } from './Transcript';
import { appliedAgentDefinition } from './AppliedAgentInstructions';

export type ObjectValue = Record<string, unknown>;
export const object = (value: unknown): ObjectValue =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : {};
export const string = (value: unknown): string => typeof value === 'string' ? value : '';

export function payload(frame: ConversationFrame): ObjectValue {
  const outer = object(frame.payload);
  return outer.payload === undefined ? outer : object(outer.payload);
}

export function frameChronology(frames: readonly ConversationFrame[], operationID: string): TranscriptChronology {
  const accepted = frames.find((frame) => frame.schema_version === 'gormlin.message.accepted.v1');
  const stamped = accepted !== undefined && accepted.created_at !== '' ? accepted : frames.find((frame) => frame.created_at !== '');
  const acceptedPayload = accepted === undefined ? {} : payload(accepted);
  const causal = object(acceptedPayload.causal);
  // A turn restored from its transcript result line has no accepted frame; the
  // result still names the generation it was accepted at.
  const result = frames.find((frame) => frame.schema_version === 'gormlin.message.result.v1');
  const generationValue = acceptedPayload.expected_conversation_generation ?? causal.conversation_generation
    ?? (result === undefined ? undefined : payload(result).conversation_generation);
  const generation = typeof generationValue === 'number' && Number.isFinite(generationValue) ? generationValue : undefined;
  return { groupId: `retained:${operationID}`, operationId: operationID, createdAt: stamped?.created_at ?? '', generation,
    sequence: accepted?.conversation_sequence ?? frames[0]?.conversation_sequence, source: 'retained', hostMessageId: typeof acceptedPayload.message_id === 'string' ? acceptedPayload.message_id : undefined,
    provenance: transcriptProvenance(acceptedPayload.provenance),
    agentDefinition: acceptedPayload.state === 'accepted' ? appliedAgentDefinition(acceptedPayload.accepted_agent_definition) : undefined };
}

export function stableRows(rows: readonly ShellMessage[], prefix: string, chronology: TranscriptChronology): ShellMessage[] {
  return rows.map((row, index) => ({
    ...row, id: `${prefix}-${index}`, chronology,
    segments: row.segments.map((segment, part) => ({ ...segment, id: `${prefix}-${index}-${part}` })),
  }));
}
export function historicalFailure(row: ShellMessage): ShellMessage {
  return { ...row, segments: row.segments.map((segment) => segment.kind === 'tool-call' && (segment.toolCall.kind === 'typed-error'
    || segment.toolCall.kind === 'outcome' && segment.toolCall.outcome === 'failed')
    ? { ...segment, toolCall: { ...segment.toolCall, historical: true } } : segment) };
}
export function terminalState(value: unknown): ComposerOperationState {
  switch (value) {
    case 'completed': case 'cancelled': case 'failed': case 'held': case 'interrupted': return value;
    default: return 'failed';
  }
}

export function nativeAbandonEvidence(frame: ConversationFrame, operationID: string): { readonly valid: boolean; readonly payload: ObjectValue } {
  const value = payload(frame);
  const context = object(value.context);
  const generation = value.generation;
  const valid = frame.operation_id === operationID
    && string(value.command_id) !== '' && string(value.receipt_id) !== '' && string(value.action_operation_id) !== ''
    && string(value.operation_id) === frame.operation_id && string(value.conversation_id) === frame.conversation_id
    && string(value.head_id) !== '' && typeof generation === 'number' && Number.isSafeInteger(generation) && generation >= 0
    && value.outcome === 'abandoned_unobserved' && value.remote_outcome === 'unobserved'
    && string(context.operation_id) === string(value.operation_id)
    && string(context.conversation_id) === string(value.conversation_id)
    && string(context.head_id) === string(value.head_id)
    && context.generation === generation
    && typeof context.authority === 'object' && context.authority !== null && !Array.isArray(context.authority)
    && string(context.credential_source) !== '';
  return { valid, payload: value };
}
