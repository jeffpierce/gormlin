import { Schema } from './schemas';
import type { NativeOrphanReleaseReply, OrphanDispatchCoordinate, OrphanInspection, OrphanRecoveryClient, OrphanReleaseReply, OrphanReleaseAction } from './orphanRecoveryWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type JsonObject = Record<string, unknown>;
const object = (value: unknown, label: string): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`);
  return value as JsonObject;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string' || value === '') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (!Number.isSafeInteger(value)) throw new Error(`Malformed ${label}.`);
  return value as number;
};
const action = (value: unknown, label: string): OrphanReleaseAction => {
  if (value !== 'release_ordinary' && value !== 'abandon_native') throw new Error(`Malformed ${label}.`);
  return value;
};
const inspection = (value: unknown): OrphanInspection => {
  const row = object(value, 'orphan inspection'); const owner = object(row.owner, 'orphan owner');
  if (owner.state !== 'alive' && owner.state !== 'dead' && owner.state !== 'unknown') throw new Error('Malformed owner.state.');
  if (typeof row.release_allowed !== 'boolean') throw new Error('Malformed release_allowed.');
  const releaseAction = row.release_action === undefined ? undefined : action(row.release_action, 'release_action');
  return {
    observation_id: text(row.observation_id, 'observation_id'), operation_id: text(row.operation_id, 'operation_id'), conversation_id: text(row.conversation_id, 'conversation_id'),
    head_id: text(row.head_id, 'head_id'), generation: integer(row.generation, 'generation'),
    owner: { state: owner.state, reason: text(owner.reason, 'owner.reason'), observed_at: text(owner.observed_at, 'owner.observed_at') },
    ...(releaseAction === undefined ? {} : { release_action: releaseAction }),
    release_allowed: row.release_allowed, remote_outcome: text(row.remote_outcome, 'remote_outcome'), message: text(row.message, 'message'),
  };
};
const replyFields = (value: unknown, commandId: string, operationId: string, outcome: string): OrphanReleaseReply => {
  const row = object(value, 'orphan release');
  if (row.command_id !== commandId || row.operation_id !== operationId || row.outcome !== outcome || row.remote_outcome !== 'unknown') throw new Error('The orphan release reply does not match the requested uncertain release.');
  return {
    command_id: text(row.command_id, 'command_id'), receipt_id: text(row.receipt_id, 'receipt_id'), action_operation_id: text(row.action_operation_id, 'action_operation_id'),
    operation_id: text(row.operation_id, 'operation_id'), conversation_id: text(row.conversation_id, 'conversation_id'), head_id: text(row.head_id, 'head_id'),
    generation: integer(row.generation, 'generation'), outcome: text(row.outcome, 'outcome'), remote_outcome: text(row.remote_outcome, 'remote_outcome'),
    created_at: text(row.created_at, 'created_at'), message: text(row.message, 'message'),
  };
};
const releaseReply = (value: unknown, commandId: string, operationId: string): OrphanReleaseReply => replyFields(value, commandId, operationId, 'released_uncertain');
const nativeReply = (value: unknown, command: OrphanDispatchCoordinate & { readonly command_id: string; readonly observation_id: string; readonly acknowledge_uncertainty: boolean }): NativeOrphanReleaseReply => {
  const row = object(value, 'native orphan abandonment');
  const context = object(row.context, 'native orphan abandonment context');
  if (text(context.receipt_id, 'context.receipt_id') !== text(row.receipt_id, 'receipt_id')
    || text(context.operation_id, 'context.operation_id') !== command.operation_id
    || text(context.conversation_id, 'context.conversation_id') !== command.conversation_id
    || text(context.head_id, 'context.head_id') !== command.expected_head_id
    || integer(context.generation, 'context.generation') !== command.expected_generation
    || typeof context.authority !== 'object' || context.authority === null || Array.isArray(context.authority)
    || text(context.credential_source, 'context.credential_source') === '') {
    throw new Error('The native orphan abandonment context does not match the requested conversation coordinate.');
  }
  return { ...replyFields(value, command.command_id, command.operation_id, 'abandoned_unknown'), context: row.context };
};
const payload = (coordinate: OrphanDispatchCoordinate): Record<string, unknown> => ({ attachment_id: coordinate.attachment_id, attachment_revision: coordinate.attachment_revision, conversation_id: coordinate.conversation_id, operation_id: coordinate.operation_id, expected_head_id: coordinate.expected_head_id, expected_generation: coordinate.expected_generation });

export function orphanRecoveryRequests(request: Request): OrphanRecoveryClient {
  return {
    async orphanInspect(coordinate) {
      const reply = inspection(await request('query', Schema.OrphanInspect, payload(coordinate), [Schema.OrphanInspect], 30_000));
      if (reply.operation_id !== coordinate.operation_id || reply.conversation_id !== coordinate.conversation_id || reply.head_id !== coordinate.expected_head_id || reply.generation !== coordinate.expected_generation) throw new Error('The orphan inspection reply does not match the selected operation coordinate.');
      return reply;
    },
    async orphanRelease(command) {
      if (command.acknowledge_uncertainty !== true) throw new Error('Release requires explicit acknowledgement of remote uncertainty.');
      const commandId = command.command_id ?? crypto.randomUUID();
      const reply = releaseReply(await request('command', Schema.OrphanRelease, { ...payload(command), command_id: commandId, observation_id: command.observation_id, acknowledge_uncertainty: command.acknowledge_uncertainty }, [Schema.OrphanRelease], 30_000), commandId, command.operation_id);
      if (reply.conversation_id !== command.conversation_id || reply.head_id !== command.expected_head_id || reply.generation !== command.expected_generation) throw new Error('The orphan release reply does not match the selected conversation coordinate.');
      return reply;
    },
    async orphanAbandonNative(command) {
      if (command.command_id === '' || command.acknowledge_uncertainty !== true) throw new Error('Native abandonment requires a command ID and explicit acknowledgement of remote uncertainty.');
      const reply = nativeReply(await request('command', Schema.NativeOrphanAbandon, { ...payload(command), command_id: command.command_id, observation_id: command.observation_id, acknowledge_uncertainty: command.acknowledge_uncertainty }, [Schema.NativeOrphanAbandon], 30_000), command);
      if (reply.conversation_id !== command.conversation_id || reply.head_id !== command.expected_head_id || reply.generation !== command.expected_generation) throw new Error('The native abandonment reply does not match the selected conversation coordinate.');
      return reply;
    },
  };
}
