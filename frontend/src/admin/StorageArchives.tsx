import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import { BoardArchived } from '../control-plane/BoardArchived';
import { useArchivedJobs } from '../control-plane/useArchivedJobs';
import { ArchivedConversations } from '../shell/ArchivedConversations';
import type { ConversationArchiveActions } from '../shell/useConversationArchive';

/** Storage uses the same archive readers and per-item commands as Board and the chat picker. */
export function StorageArchives({ client, conversations, onOpenConversation }: {
  readonly client: HostClient;
  readonly conversations: ConversationArchiveActions;
  readonly onOpenConversation: (id: string) => Promise<void>;
}) {
  const archived = useArchivedJobs(client, undefined, true, 'admin');
  const [error, setError] = useState('');
  return <div className="adminRuntime__card storage__card">
    <h2>Manage archives</h2>
    <h3>Archived conversations</h3>
    <ArchivedConversations actions={conversations} onFailed={setError} surface="admin" />
    {error && <p className="storage__error" role="alert">{error}</p>}
    <BoardArchived archived={archived} onOpenConversation={onOpenConversation} storage />
  </div>;
}
