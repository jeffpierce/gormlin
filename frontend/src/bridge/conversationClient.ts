import { conversationContinuityRequests } from './conversationContinuityClient';
import { conversationInboxRequests } from './conversationInboxClient';
import { conversationNoticeRequests } from './conversationNoticeClient';
import { conversationBranchRequests } from './conversationBranchClient';
import { conversationArchiveRequests } from './conversationArchiveClient';
import { agentLifecycleRequests } from './agentLifecycleClient';
import type { TranscriptPage } from './generated/wireDetail.gen';
import {
  SchemaAgentConversationNew, SchemaConversationAck, SchemaConversationCatalog, SchemaConversationDetach,
  SchemaConversationDuplicate, SchemaConversationFrames, SchemaConversationHistory, SchemaConversationHydrate, SchemaConversationNew,
  SchemaConversationPromote, SchemaConversationRename, SchemaConversationResume, SchemaConversationTabPreference,
} from './generated/conversation.gen';
import type {
  ConversationAckReply, ConversationAckRequest, ConversationAttachment, ConversationCatalog, ConversationCoordinate, ConversationFramePage,
  ConversationFramesRequest, ConversationHistoryPage, ConversationHistoryRequest, ConversationHydrateRequest, ConversationHydrationReply as ConversationHydrationWire, DetachConversationCommand,
  DuplicateConversationCommand, NewAgentConversationCommand, NewConversationCommand, PromoteConversationCommand,
  RenameConversationCommand, ResumeConversationCommand, ConversationTabPreferenceCommand,
} from './generated/conversation.gen';
import type { ConversationMutation } from './generated/conversationBranch.gen';

/** A catalog mutation receipt; the open attachment is null when the host sends none (omitted on the wire). */
export type ConversationMutationReply = Omit<ConversationMutation, 'attachment'> & { readonly attachment: ConversationAttachment | null };

/** The page stamps command identity when the caller has none; the host owns the named revisions. */
type Stamped<T extends { readonly command_id: string }, Host extends keyof T = never> =
  Omit<T, 'command_id' | Host> & { readonly command_id?: string };

// Every conversation action names only its target: the host applies it to the
// conversation as it is, so no route, head, attachment or revision snapshot is sent.
export type ConversationCatalogRequest = { readonly limit?: number; readonly cursor?: string };
export type NewConversationRequest = Stamped<NewConversationCommand>;
export type NewAgentConversationRequest = Stamped<NewAgentConversationCommand, 'expected_config_revision' | 'expected_definition_revision'>;
export type RenameConversationRequest = Stamped<RenameConversationCommand>;
export type ResumeConversationRequest = Stamped<ResumeConversationCommand>;
export type PromoteConversationRequest = Stamped<PromoteConversationCommand>;
export type DetachConversationRequest = Stamped<DetachConversationCommand>;
export type DuplicateConversationRequest = Stamped<DuplicateConversationCommand>;
export type ConversationTabPreferenceRequest = Stamped<ConversationTabPreferenceCommand>;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

const commandId = (value?: string): string => value ?? crypto.randomUUID();
const clampLimit = (limit?: number): number => Math.max(1, Math.min(100, limit ?? 100));

export type ConversationHydrationReply = Omit<ConversationHydrationWire, 'transcript' | 'history'> & {
  readonly transcript: ConversationCoordinate;
  readonly history: ConversationHistoryPage;
};

// An already-running page can reconnect to a host on either side of an update.
type LegacyHydrationReply = Omit<ConversationHydrationWire, 'transcript' | 'history'> & {
  readonly transcript: TranscriptPage;
  readonly history?: undefined;
};

function checkHistory(page: ConversationHistoryPage, previousCursor?: string): void {
  if (!Array.isArray(page?.items) || page.older_cursor !== undefined &&
      (typeof page.older_cursor !== 'string' || page.older_cursor === '' || page.older_cursor === previousCursor)) {
    throw new Error('The host returned a malformed conversation history page.');
  }
}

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
      { command_id: commandId(payload.command_id), ...(payload.title === undefined ? {} : { title: payload.title }) }),
    conversationRename: (payload: RenameConversationRequest) => mutation(SchemaConversationRename,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id, title: payload.title }),
    conversationResume: (payload: ResumeConversationRequest) => mutation(SchemaConversationResume,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id }),
    conversationPromote: (payload: PromoteConversationRequest) => mutation(SchemaConversationPromote,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id }),
    conversationDetach: (payload: DetachConversationRequest) => mutation(SchemaConversationDetach,
      { command_id: commandId(payload.command_id), attachment_id: payload.attachment_id }),
    conversationDuplicate: (payload: DuplicateConversationRequest) => mutation(SchemaConversationDuplicate,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id,
        ...(payload.title === undefined ? {} : { title: payload.title }) }),
    conversationTabPreference: (payload: ConversationTabPreferenceRequest) => mutation(SchemaConversationTabPreference,
      { command_id: commandId(payload.command_id), conversation_id: payload.conversation_id,
        ...(payload.pinned === undefined ? {} : { pinned: payload.pinned }), ...(payload.muted === undefined ? {} : { muted: payload.muted }) }),
    conversationHydrate: async (payload: ConversationHydrateRequest): Promise<ConversationHydrationReply> => {
      const reply = await query<ConversationHydrationWire | LegacyHydrationReply>(SchemaConversationHydrate, { ...payload, paged_history: true });
      if (reply.history !== undefined) {
        checkHistory(reply.history);
        return { ...reply, history: reply.history };
      }

      // A phone can keep this bundle open if the operator rolls the host back.
      const { messages, ...coordinate } = reply.transcript as TranscriptPage;
      if (!Array.isArray(messages)) throw new Error('The host returned an incomplete conversation transcript.');
      return { ...reply, transcript: coordinate, history: {
        items: messages.map((entry) => ({ entry_id: entry.MessageID, entries: [entry] })),
      } };
    },
    conversationHistory: async (payload: ConversationHistoryRequest): Promise<ConversationHistoryPage> => {
      const page = await query<ConversationHistoryPage>(SchemaConversationHistory, payload);
      checkHistory(page, payload.older_cursor);
      return page;
    },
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
