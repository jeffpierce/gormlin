import { useCallback, useMemo } from 'react';
import type { HostClient } from '../bridge/client';
import type { ArchivedConversationList } from '../bridge/conversationArchiveRequests';

/** What the picker can do with a saved conversation besides open it. */
export interface ConversationArchiveActions {
  readonly archive: (conversationId: string) => Promise<void>;
  readonly remove: (conversationId: string) => Promise<void>;
  readonly unarchive: (conversationId: string) => Promise<void>;
  readonly listArchived: () => Promise<ArchivedConversationList>;
}

/**
 * Archive and delete are host actions on the transcript file. A tab still open
 * for the conversation is closed afterwards (closing a tab alone never
 * archives); a host refusal (reply running, an agent's current conversation)
 * is thrown with its cause and nothing is closed.
 */
export function useConversationArchive(client: HostClient, refresh: () => Promise<unknown>,
  closeTab: (id: string) => Promise<void>, isOpen: (id: string) => boolean): ConversationArchiveActions {
  const leave = useCallback(async (id: string, act: (id: string) => Promise<unknown>) => {
    await act(id);
    if (isOpen(id)) {
      try { await closeTab(id); }
      catch (error) { throw new Error(`The conversation left the list, but its tab could not be closed: ${error instanceof Error ? error.message : 'unknown cause'}`); }
    }
    await refresh();
  }, [closeTab, isOpen, refresh]);
  return useMemo(() => ({
    archive: (id) => leave(id, client.conversationArchive),
    remove: (id) => leave(id, client.conversationDelete),
    unarchive: async (id) => { await client.conversationUnarchive(id); await refresh(); },
    listArchived: () => client.conversationArchived(),
  }), [client, leave, refresh]);
}
