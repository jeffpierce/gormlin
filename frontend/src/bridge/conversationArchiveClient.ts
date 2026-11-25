import { SchemaConversationArchive, SchemaConversationArchived, SchemaConversationDelete, SchemaConversationUnarchive } from './generated/conversationArchive.gen';
import type { ArchivedConversationList, ConversationArchiveReply } from './generated/conversationArchive.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationArchiveRequests(request: Request) {
  // Archive and delete apply after a reply running in the conversation finishes, so the page waits for the
  // host's answer with no clock of its own (deadline 0).
  const act = async (schema: string, conversationId: string, archiveMonth?: string) =>
    await request('command', schema, { conversation_id: conversationId, ...(archiveMonth ? { archive_month: archiveMonth } : {}) }, [schema], 0) as ConversationArchiveReply;
  return {
    conversationArchive: (conversationId: string) => act(SchemaConversationArchive, conversationId),
    conversationUnarchive: (conversationId: string) => act(SchemaConversationUnarchive, conversationId),
    conversationDelete: (conversationId: string, archiveMonth?: string) => act(SchemaConversationDelete, conversationId, archiveMonth),
    conversationArchived: async (cursor = '') =>
      await request('query', SchemaConversationArchived, { cursor }, [SchemaConversationArchived], 15_000) as ArchivedConversationList,
  };
}
