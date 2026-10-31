/** Archive moves a transcript into transcripts/archive/; delete removes the file. */
export const CONVERSATION_ARCHIVE = 'gormlin.conversation.archive.v1';
export const CONVERSATION_UNARCHIVE = 'gormlin.conversation.unarchive.v1';
export const CONVERSATION_DELETE = 'gormlin.conversation.delete.v1';
export const CONVERSATION_ARCHIVED = 'gormlin.conversation.archived.v1';

export interface ConversationArchiveReply {
  readonly conversation_id: string;
  readonly action: 'archive' | 'unarchive' | 'delete';
  readonly title: string;
  readonly kind: string;
}

export interface ArchivedConversation {
  readonly conversation_id: string;
  readonly standing_agent_id: string;
  readonly title: string;
  readonly kind: string;
  readonly generation: number;
  readonly created_at: string;
}

export interface ArchivedConversationList {
  readonly conversations: readonly ArchivedConversation[];
  readonly truncated: boolean;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

function archiveReply(value: unknown, schema: string): ConversationArchiveReply {
  const row = value as Record<string, unknown> | null;
  if (typeof row !== 'object' || row === null || typeof row.conversation_id !== 'string' || typeof row.title !== 'string') throw new Error(`Malformed ${schema} reply.`);
  return row as unknown as ConversationArchiveReply;
}

export function conversationArchiveRequests(request: Request) {
  const act = async (schema: string, conversationId: string) =>
    archiveReply(await request('command', schema, { conversation_id: conversationId }, [schema], 15_000), schema);
  return {
    conversationArchive: (conversationId: string) => act(CONVERSATION_ARCHIVE, conversationId),
    conversationUnarchive: (conversationId: string) => act(CONVERSATION_UNARCHIVE, conversationId),
    conversationDelete: (conversationId: string) => act(CONVERSATION_DELETE, conversationId),
    conversationArchived: async (): Promise<ArchivedConversationList> => {
      const reply = await request('query', CONVERSATION_ARCHIVED, {}, [CONVERSATION_ARCHIVED], 15_000) as Record<string, unknown> | null;
      if (typeof reply !== 'object' || reply === null || !Array.isArray(reply.conversations)) throw new Error(`Malformed ${CONVERSATION_ARCHIVED} reply.`);
      return reply as unknown as ArchivedConversationList;
    },
  };
}
