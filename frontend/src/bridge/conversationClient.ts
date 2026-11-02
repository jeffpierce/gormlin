import { conversationContinuityRequests } from './conversationContinuityClient';
import { conversationInboxRequests } from './conversationInboxClient';
import { conversationNoticeRequests } from './conversationNoticeClient';
import { conversationBranchRequests } from './conversationBranchClient';
import { conversationArchiveRequests } from './conversationArchiveClient';
import { agentLifecycleRequests } from './agentLifecycleClient';
import {
  SchemaAgentConversationNew, SchemaConversationAck, SchemaConversationCatalog, SchemaConversationDetach,
  SchemaConversationDuplicate, SchemaConversationFrames, SchemaConversationHydrate, SchemaConversationNew,
  SchemaConversationPromote, SchemaConversationRename, SchemaConversationResume, SchemaConversationTabPreference,
} from './generated/conversation.gen';
import type {
  ConversationAckReply, ConversationAckRequest, ConversationAttachment, ConversationCatalog, ConversationFramePage,
  ConversationFramesRequest, ConversationHydrateRequest, ConversationHydrationReply, DetachConversationCommand,
  DuplicateConversationCommand, NewAgentConversationCommand, NewConversationCommand, PromoteConversationCommand,
  RenameConversationCommand, ResumeConversationCommand, ConversationTabPreferenceCommand,
} from './generated/conversation.gen';
import type { ConversationMutation } from './generated/conversationBranch.gen';

/** A catalog mutation receipt; the open attachment is null when the host sends none (omitted on the wire). */
export type ConversationMutationReply = Omit<ConversationMutation, 'attachment'> & { readonly attachment: ConversationAttachment | null };

/** The page stamps command identity when the caller has none; the host owns the named revisions. */
type Stamped<T extends { readonly command_id: string }, Host extends keyof T = never> =
  Omit<T, 'command_id' | Host> & { readonly command_id?: string };

export type ConversationCatalogRequest = { readonly limit?: number; readonly cursor?: string };
export type NewConversationRequest = Stamped<NewConversationCommand, 'expected_route_revision'>;
export type NewAgentConversationRequest = Stamped<NewAgentConversationCommand, 'expected_config_revision' | 'expected_definition_revision'>;
export type RenameConversationRequest = Stamped<RenameConversationCommand>;
export type ResumeConversationRequest = Stamped<ResumeConversationCommand>;
export type PromoteConversationRequest = Stamped<PromoteConversationCommand>;
export type DetachConversationRequest = Stamped<DetachConversationCommand>;
export type DuplicateConversationRequest = Stamped<DuplicateConversationCommand>;
export type ConversationTabPreferenceRequest = Omit<Stamped<ConversationTabPreferenceCommand>, 'expected_presentation_revision'>
  & { readonly expected_presentation_revision?: number };

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

const commandId = (value?: string): string => value ?? crypto.randomUUID();
const clampLimit = (limit?: number): number => Math.max(1, Math.min(100, limit ?? 100));

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationRequests(request: Request) {
  const query = <R>(schema: string, payload: object) => request('query', schema, { ...payload }, [schema], 30_000) as Promise<R>;
  const command = <R>(schema: string, payload: object) => request('command', schema, { ...payload }, [schema], 30_000) as Promise<R>;
  const mutation = async (schema: string, payload: object): Promise<ConversationMutationReply> => {
    const reply = await command<ConversationMutation>(schema, payload);
    return { ...reply, attachment: reply.attachment ?? null };
  };
  return {
    ...conversationContinuityRequests(request),
    ...conversationInboxRequests(request),
    ...conversationNoticeRequests(request),
    ...conversationBranchRequests(request),
    ...conversationArchiveRequests(request),
    ...agentLifecycleRequests(request),
    agentConversationNew: (payload: NewAgentConversationRequest) => mutation(SchemaAgentConversationNew, { ...payload, command_id: commandId(payload.command_id) }),
    conversationCatalog: (payload: ConversationCatalogRequest) => query<ConversationCatalog>(SchemaConversationCatalog,
      { limit: clampLimit(payload.limit), ...(payload.cursor === undefined ? {} : { cursor: payload.cursor }) }),
    conversationNew: (payload: NewConversationRequest) => mutation(SchemaConversationNew,
      { command_id: commandId(payload.command_id), standing_route_id: payload.standing_route_id, ...(payload.title === undefined ? {} : { title: payload.title }) }),
    conversationRename: (payload: RenameConversationRequest) => mutation(SchemaConversationRename,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id, expected_metadata_revision: payload.expected_metadata_revision, title: payload.title }),
    conversationResume: (payload: ResumeConversationRequest) => mutation(SchemaConversationResume,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id }),
    conversationPromote: (payload: PromoteConversationRequest) => mutation(SchemaConversationPromote,
      { command_id: commandId(payload.command_id), standing_route_id: payload.standing_route_id, expected_route_revision: payload.expected_route_revision,
        conversation_id: payload.conversation_id, expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation }),
    conversationDetach: (payload: DetachConversationRequest) => mutation(SchemaConversationDetach,
      { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id }),
    conversationDuplicate: (payload: DuplicateConversationRequest) => mutation(SchemaConversationDuplicate,
      { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id, conversation_id: payload.conversation_id,
        expected_head_id: payload.expected_head_id, expected_conversation_generation: payload.expected_conversation_generation,
        ...(payload.title === undefined ? {} : { title: payload.title }) }),
    conversationTabPreference: (payload: ConversationTabPreferenceRequest) => mutation(SchemaConversationTabPreference,
      { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id, conversation_id: payload.conversation_id,
        expected_presentation_revision: payload.expected_presentation_revision ?? 0,
        ...(payload.pinned === undefined ? {} : { pinned: payload.pinned }), ...(payload.muted === undefined ? {} : { muted: payload.muted }) }),
    conversationHydrate: (payload: ConversationHydrateRequest) => query<ConversationHydrationReply>(SchemaConversationHydrate, payload),
    conversationFrames: async (payload: Omit<ConversationFramesRequest, 'limit'> & { readonly limit?: number }): Promise<ConversationFramePage> => {
      const page = await query<ConversationFramePage>(SchemaConversationFrames, { ...payload, limit: clampLimit(payload.limit) });
      // A page that claims more frames without advancing would spin the replay loop forever.
      if (page.has_more && page.through_sequence === payload.after_sequence) throw new Error('Malformed conversation frame page.');
      return page;
    },
    conversationAck: (payload: ConversationAckRequest) => command<ConversationAckReply>(SchemaConversationAck, payload),
  };
}

export type ConversationRequestClient = ReturnType<typeof conversationRequests>;
