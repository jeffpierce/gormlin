import { Schema } from './schemas';
import { conversationContinuityRequests } from './conversationContinuityRequests';
import { conversationInboxRequests } from './conversationInboxRequests';
import { conversationNoticeRequests } from './conversationNoticeRequests';
import { conversationBranchRequests } from './conversationBranchRequests';
import { conversationArchiveRequests } from './conversationArchiveRequests';
import { agentLifecycleRequests } from './agentLifecycleRequests';
import type {
  ConversationAckRequest,
  ConversationAckReply,
  ConversationCatalogReply,
  ConversationCatalogRequest,
  ConversationFramePage,
  ConversationFramesRequest,
  ConversationHydrateRequest,
  ConversationHydrationReply,
  ConversationMutationReply,
  DetachConversationRequest,
  NewConversationRequest,
  RenameConversationRequest,
  NewAgentConversationRequest,
  PromoteConversationRequest,
  ResumeConversationRequest,
  DuplicateConversationRequest, ConversationTabPreferenceRequest,
} from './conversationWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type JsonObject = Record<string, unknown>;

const object = (value: unknown, label: string): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`);
  return value as JsonObject;
};
const commandId = (value?: string): string => value ?? crypto.randomUUID();
const query = (request: Request, schema: string, payload: Record<string, unknown>, deadline = 30_000): Promise<JsonObject> =>
  request('query', schema, payload, [schema], deadline).then((value) => object(value, schema));
const command = (request: Request, schema: string, payload: Record<string, unknown>, deadline = 30_000): Promise<JsonObject> =>
  request('command', schema, payload, [schema], deadline).then((value) => object(value, schema));

function conversationFramePage(value: unknown, conversationId: string, after: number, limit: number): ConversationFramePage {
  const row = object(value, 'conversation frames');
  const attachment = object(row.attachment, 'conversation frames attachment');
  if (attachment.conversation_id !== conversationId || !Number.isSafeInteger(attachment.attachment_revision)
    || !Array.isArray(row.frames) || row.frames.length > limit || !Number.isSafeInteger(row.through_sequence)
    || (row.through_sequence as number) < after || typeof row.has_more !== 'boolean'
    || (row.has_more && row.through_sequence === after)) throw new Error('Malformed conversation frame page.');
  const frames = row.frames.map((value, index) => {
    const frame = object(value, `conversation frames[${index}]`);
    if (typeof frame.frame_id !== 'string' || typeof frame.conversation_id !== 'string'
      || frame.conversation_id !== conversationId || !Number.isSafeInteger(frame.conversation_sequence)
      || (frame.conversation_sequence as number) <= after || (frame.conversation_sequence as number) > (row.through_sequence as number)
      || typeof frame.operation_id !== 'string' || typeof frame.schema_version !== 'string'
      || typeof frame.created_at !== 'string' || !('payload' in frame)) throw new Error('Malformed conversation frame page.');
    const previous = index === 0 ? after : (row.frames as JsonObject[])[index - 1].conversation_sequence as number;
    if ((frame.conversation_sequence as number) <= previous) throw new Error('Malformed conversation frame page.');
    return frame as unknown as ConversationFramePage['frames'][number];
  });
  return { attachment: attachment as unknown as ConversationFramePage['attachment'], frames,
    through_sequence: row.through_sequence as number, has_more: row.has_more };
}

export interface ConversationRequestClient extends ReturnType<typeof conversationContinuityRequests>, ReturnType<typeof conversationInboxRequests>, ReturnType<typeof conversationNoticeRequests>, ReturnType<typeof conversationBranchRequests>, ReturnType<typeof conversationArchiveRequests>, ReturnType<typeof agentLifecycleRequests> {
  readonly agentConversationNew: (payload: NewAgentConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationCatalog: (payload: ConversationCatalogRequest) => Promise<ConversationCatalogReply>;
  readonly conversationNew: (payload: NewConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationRename: (payload: RenameConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationResume: (payload: ResumeConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationPromote: (payload: PromoteConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationDetach: (payload: DetachConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationDuplicate: (payload: DuplicateConversationRequest) => Promise<ConversationMutationReply>;
  readonly conversationTabPreference: (payload: ConversationTabPreferenceRequest) => Promise<ConversationMutationReply>;
  readonly conversationHydrate: (payload: ConversationHydrateRequest) => Promise<ConversationHydrationReply>;
  readonly conversationFrames: (payload: ConversationFramesRequest) => Promise<ConversationFramePage>;
  readonly conversationAck: (payload: ConversationAckRequest) => Promise<ConversationAckReply>;
}

export function conversationRequests(request: Request): ConversationRequestClient {
  return {
    ...conversationContinuityRequests(request),
    ...conversationInboxRequests(request),
    ...conversationNoticeRequests(request),
    ...conversationBranchRequests(request),
    ...conversationArchiveRequests(request),
    ...agentLifecycleRequests(request),
    agentConversationNew: (payload) => command(request, Schema.AgentConversationNew, { ...payload, command_id: commandId(payload.command_id) }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationCatalog: (payload) => query(request, Schema.ConversationCatalog, {
      limit: Math.max(1, Math.min(100, payload.limit ?? 100)), ...(payload.cursor === undefined ? {} : { cursor: payload.cursor }),
      ...(payload.expected_catalog_revision === undefined ? {} : { expected_catalog_revision: payload.expected_catalog_revision }),
    }) as Promise<unknown> as Promise<ConversationCatalogReply>,
    conversationNew: (payload) => command(request, Schema.ConversationNew, { command_id: commandId(payload.command_id), standing_route_id: payload.standing_route_id, ...(payload.title === undefined ? {} : { title: payload.title }) }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationRename: (payload) => command(request, Schema.ConversationRename, { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id, expected_metadata_revision: payload.expected_metadata_revision, title: payload.title }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationResume: (payload) => command(request, Schema.ConversationResume, { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationPromote: (payload) => command(request, Schema.ConversationPromote, { command_id: commandId(payload.command_id), standing_route_id: payload.standing_route_id, expected_route_revision: payload.expected_route_revision, conversation_id: payload.conversation_id, expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationDetach: (payload) => command(request, Schema.ConversationDetach, { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationDuplicate: (payload) => command(request, Schema.ConversationDuplicate, { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id, conversation_id: payload.conversation_id, expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation, ...(payload.title === undefined ? {} : { title: payload.title }) }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationTabPreference: (payload) => command(request, Schema.ConversationTabPreference, { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id, conversation_id: payload.conversation_id, expected_presentation_revision: payload.expected_presentation_revision ?? 0, ...(payload.pinned === undefined ? {} : { pinned: payload.pinned }), ...(payload.muted === undefined ? {} : { muted: payload.muted }) }) as Promise<unknown> as Promise<ConversationMutationReply>,
    conversationHydrate: (payload) => query(request, Schema.ConversationHydrate, payload as unknown as Record<string, unknown>) as Promise<unknown> as Promise<ConversationHydrationReply>,
    conversationFrames: async (payload) => {
      const limit = Math.max(1, Math.min(100, payload.limit ?? 100));
      return conversationFramePage(await query(request, Schema.ConversationFrames, { ...payload, limit }),
        payload.conversation_id, payload.after_sequence, limit);
    },
    conversationAck: (payload) => command(request, Schema.ConversationAck, payload as unknown as Record<string, unknown>) as Promise<unknown> as Promise<ConversationAckReply>,
  };
}
