import { useCallback, useState } from 'react';
import type { ArchivedConversation } from '../bridge/generated/conversationArchive.gen';
import type { ConversationArchiveActions } from './useConversationArchive';
import { DeleteWithConfirm, failureText } from './ConversationRowActions';
import './ConversationRowActions.css';

/** The archived list: read from transcripts/archive/ each time it is opened. */
export function ArchivedConversations({ actions, onFailed }: {
  readonly actions: ConversationArchiveActions; readonly onFailed: (text: string) => void;
}) {
  const [rows, setRows] = useState<readonly ArchivedConversation[] | null>(null);
  const [cursor, setCursor] = useState('');
  const [loading, setLoading] = useState(false);
  const load = useCallback(async (next = '') => {
    setLoading(true);
    try { const list = await actions.listArchived(next); setRows((previous) => next ? [...(previous ?? []), ...list.conversations] : list.conversations); setCursor(list.next_cursor ?? ''); }
    catch (error) { onFailed(failureText(error, 'The archived list could not be read. Refresh the list and try again.')); }
    finally { setLoading(false); }
  }, [actions, onFailed]);
  const unarchive = async (id: string) => {
    try { await actions.unarchive(id); await load(); }
    catch (error) { onFailed(failureText(error, 'Unarchive failed.')); }
  };
  const remove = async (id: string) => { await actions.remove(id); await load(); };
  return <div className="archivedConversations">
    <button type="button" className="archivedConversations__toggle target-size" aria-expanded={rows !== null}
      onClick={() => { if (rows === null) void load(); else setRows(null); }}>{rows === null ? 'Archived…' : 'Hide archived'}</button>
    {rows !== null && (rows.length === 0 ? <p className="conversationWorkflowControls__empty" role="status">No archived conversations.</p>
      : <div role="list" aria-label="Archived conversations">
        {rows.map((row) => {
          const title = row.title || `Conversation ${row.conversation_id.slice(0, 8)}`;
          return <div key={row.conversation_id} role="listitem" className="archivedConversations__row">
            <span className="archivedConversations__title">{title}</span>
            <span className="archivedConversations__meta">{row.kind}</span>
            <button type="button" className="conversationRowActions__button target-size" aria-label={`Unarchive ${title}`} onClick={() => void unarchive(row.conversation_id)}>Unarchive</button>
            <DeleteWithConfirm title={title} onDelete={() => remove(row.conversation_id)} onFailed={onFailed} />
          </div>;
        })}
        {cursor && <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load(cursor)}>Load more archived conversations</button>}
        <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load()}>Refresh archived conversations</button>
      </div>)}
  </div>;
}
