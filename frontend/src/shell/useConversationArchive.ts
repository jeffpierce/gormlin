import { useCallback, useMemo } from 'react';
import type { HostClient } from '../bridge/client';
import type { ArchivedConversationList } from '../bridge/generated/conversationArchive.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { failureText } from './ConversationRowActions';

/** What the picker can do with a saved conversation besides open it. */
export interface ConversationArchiveActions {
  readonly archive: (conversationId: string) => Promise<void>;
  readonly remove: (conversationId: string, archiveMonth?: string) => Promise<void>;
  readonly unarchive: (conversationId: string) => Promise<void>;
  readonly listArchived: (cursor?: string) => Promise<ArchivedConversationList & { next_cursor?: string }>;
  readonly refreshCatalogAfterDelete: () => Promise<void>;
  /** Names local unsent work in a conversation ('an unsent draft', ...), or '' when there is none. Delete shows it in its inline prompt. */
  readonly unsent?: (conversationId: string) => string;
}

/**
 * Archive and delete are host actions on the transcript file. The host closes
 * the conversation's attachment and saved tab itself, so the window only drops
 * its local tab afterwards; there is nothing left to detach. With a
 * reply running in the conversation the host applies the action when that reply
 * finishes, so the promise settles then; an agent's current conversation is
 * archived too, and the host starts a new one for that agent. A failure is
 * thrown with its cause and nothing is dropped.
 */
export function useConversationArchive(client: HostClient, refresh: () => Promise<unknown>,
  forgetTab: (id: string) => void, isOpen: (id: string) => boolean,
  beginLeave: (id: string) => () => void): ConversationArchiveActions {
  const leave = useCallback(async (id: string, act: (id: string) => Promise<unknown>, refreshAfter = true) => {
    const release = beginLeave(id);
    try {
      await act(id);
      if (isOpen(id)) forgetTab(id);
      if (refreshAfter) await refresh();
    } finally { release(); }
  }, [beginLeave, forgetTab, isOpen, refresh]);
  return useMemo(() => ({
    archive: (id) => leave(id, client.conversationArchive),
    remove: (id, month) => leave(id, (target) => client.conversationDelete(target, month), month === undefined),
    unarchive: async (id) => { await client.conversationUnarchive(id); await refresh(); },
    listArchived: (cursor) => client.conversationArchived(cursor),
    refreshCatalogAfterDelete: async () => {
      try { await refresh(); }
      catch (error) {
        reportActiveUIEvent({ level: 'warn', event: 'archive.catalog.refresh_failed', surface: 'shell',
          cause: failureText(error, 'The conversation list could not be refreshed.') });
      }
    },
  }), [client, leave, refresh]);
}
