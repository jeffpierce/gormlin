import { useCallback } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';

/** Rename replaces the conversation's title as it is now, even for a detached conversation. */
export function useConversationRename(client: HostClient, refresh: () => Promise<ConversationCatalogEntry[]>) {
  return useCallback(async (conversationId: string, title: string) => {
    const mutation = await client.conversationRename({ conversation_id: conversationId, title: title.trim() });
    if (mutation.conversation.conversation_id !== conversationId) throw new Error('The host acknowledged a different conversation. Refresh saved conversations.');
    try { await refresh(); }
    catch { throw new Error('Name saved, but the conversation list could not refresh. The title will update after the next successful refresh.'); }
  }, [client, refresh]);
}
