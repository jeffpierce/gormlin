import { useCallback, useState } from 'react';
import type { ArchivedConversation } from '../bridge/generated/conversationArchive.gen';
import type { ConversationArchiveActions } from './useConversationArchive';
import { DeleteWithConfirm, failureText } from './ConversationRowActions';
import { ArchiveMonthHeader } from './ArchiveMonthHeader';
import { deleteArchivedMonth, groupByMonth } from './archiveMonths';
import './ConversationRowActions.css';

/** The archived list: read from transcripts/archive/ each time it is opened, grouped by month, newest first. */
export function ArchivedConversations({ actions, onFailed }: {
  readonly actions: ConversationArchiveActions; readonly onFailed: (text: string) => void;
}) {
  const [rows, setRows] = useState<readonly ArchivedConversation[] | null>(null);
  const [cursor, setCursor] = useState('');
  const [loading, setLoading] = useState(false);
  const [monthResult, setMonthResult] = useState('');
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
  const titleOf = (row: ArchivedConversation) => row.title || `Conversation ${row.conversation_id.slice(0, 8)}`;
  const removeMonth = async (month: string) => {
    setMonthResult('');
    const result = await deleteArchivedMonth({
      month, noun: 'archived chats', surface: 'shell',
      readPage: async (from) => { const list = await actions.listArchived(from); return { rows: list.conversations, next: list.next_cursor ?? '' }; },
      monthOf: (row) => row.month, idOf: (row) => row.conversation_id, nameOf: titleOf,
      remove: (id) => actions.remove(id), causeOf: (error) => failureText(error, 'the delete was refused'),
    });
    setMonthResult(result);
    await load();
  };
  return <div className="archivedConversations">
    <button type="button" className="archivedConversations__toggle target-size" aria-expanded={rows !== null}
      onClick={() => { if (rows === null) void load(); else { setRows(null); setMonthResult(''); } }}>{rows === null ? 'Archived…' : 'Hide archived'}</button>
    {monthResult && <p className="archivedConversations__result" role="status">{monthResult}</p>}
    {rows !== null && (rows.length === 0 ? <p className="conversationWorkflowControls__empty" role="status">No archived conversations.</p>
      : <div role="list" aria-label="Archived conversations">
        {groupByMonth(rows, (row) => row.month).map((group) => <div key={group.month} role="listitem" className="archiveMonth">
          <ArchiveMonthHeader month={group.month} shown={group.rows.length} noun="archived chats" disabled={loading} onDelete={removeMonth} />
          <div role="list" aria-label={`Archived conversations of ${group.month}`}>
            {group.rows.map((row) => {
              const title = titleOf(row);
              return <div key={row.conversation_id} role="listitem" className="archivedConversations__row">
                <span className="archivedConversations__title">{title}</span>
                <span className="archivedConversations__meta">{row.kind}</span>
                {row.archived_at && <span className="archivedConversations__meta">Archived <time dateTime={row.archived_at}>{new Date(row.archived_at).toLocaleDateString()}</time></span>}
                <button type="button" className="conversationRowActions__button target-size" aria-label={`Unarchive ${title}`} onClick={() => void unarchive(row.conversation_id)}>Unarchive</button>
                <DeleteWithConfirm title={title} onDelete={() => remove(row.conversation_id)} onFailed={onFailed} />
              </div>;
            })}
          </div>
        </div>)}
        {cursor && <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load(cursor)}>Load more archived conversations</button>}
        <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load()}>Refresh archived conversations</button>
      </div>)}
  </div>;
}
