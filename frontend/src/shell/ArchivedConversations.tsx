import { useCallback, useEffect, useRef, useState } from 'react';
import type { ArchivedConversation } from '../bridge/generated/conversationArchive.gen';
import type { UISurface } from '../bridge/generated/uiEvent.gen';
import type { ConversationArchiveActions } from './useConversationArchive';
import { DeleteWithConfirm, failureText } from './ConversationRowActions';
import { ArchiveMonthHeader } from './ArchiveMonthHeader';
import { archiveItemGone, deleteArchivedMonth, groupByMonth } from './archiveMonths';
import { typedErrorOf } from './transcriptModel';
import './ConversationRowActions.css';

const titleOf = (row: ArchivedConversation) => row.title || `Conversation ${row.conversation_id.slice(0, 8)}`;

/** The picker and Admin read the same archive, grouped by month. */
export function ArchivedConversations({ actions, onFailed, surface = 'shell' }: {
  readonly actions: ConversationArchiveActions; readonly onFailed: (text: string) => void;
  readonly surface?: UISurface;
}) {
  const [open, setOpen] = useState(false);
  const openRef = useRef(false);
  const sequence = useRef(0);
  const [rows, setRows] = useState<readonly ArchivedConversation[] | null>(null);
  const [cursor, setCursor] = useState('');
  const [loading, setLoading] = useState(false);
  const [monthResult, setMonthResult] = useState('');
  const [monthBusy, setMonthBusy] = useState(false);
  const listArchived = actions.listArchived;

  const load = useCallback(async (next = '') => {
    if (!openRef.current) return;
    const read = ++sequence.current;
    setLoading(true);
    try {
      const list = await listArchived(next);
      if (sequence.current !== read) return;
      setRows((previous) => {
        if (!next || !previous || list.cursor_reset) return list.conversations;
        const ids = new Set(previous.map((row) => row.conversation_id));
        return [...previous, ...list.conversations.filter((row) => !ids.has(row.conversation_id))];
      });
      setCursor(list.next_cursor ?? '');
    } catch (error) {
      if (sequence.current === read) onFailed(failureText(error, 'The archive could not be read. Refresh the list and try again.'));
    } finally {
      if (sequence.current === read) setLoading(false);
    }
  }, [listArchived, onFailed]);

  useEffect(() => () => { sequence.current++; openRef.current = false; }, []);
  useEffect(() => {
    if (!open) return undefined;
    const reread = () => { if (document.visibilityState === 'visible') void load(); };
    window.addEventListener('focus', reread);
    document.addEventListener('visibilitychange', reread);
    return () => {
      window.removeEventListener('focus', reread);
      document.removeEventListener('visibilitychange', reread);
    };
  }, [open, load]);

  const toggle = () => {
    openRef.current = !open;
    setOpen(!open);
    if (!open) { void load(); return; }
    sequence.current++;
    setRows(null);
    setCursor('');
    setLoading(false);
    setMonthResult('');
  };

  const unarchive = async (id: string) => {
    try { await actions.unarchive(id); }
    catch (error) { if (typedErrorOf(error)?.code !== 'ERR-CONVERSATION-MISSING') onFailed(failureText(error, 'Unarchive failed.')); }
    finally { await load(); }
  };

  const remove = async (row: ArchivedConversation) => {
    try { await actions.remove(row.conversation_id, row.month); }
    catch (error) { if (!archiveItemGone(error)) throw error; }
    finally { await Promise.all([load(), actions.refreshCatalogAfterDelete()]); }
  };

  const removeMonth = async (month: string) => {
    setMonthBusy(true);
    setMonthResult('');
    try {
      const result = await deleteArchivedMonth({
        month, noun: 'archived chats', surface,
        readPage: async (from) => { const list = await listArchived(from); return { rows: list.conversations, next: list.next_cursor ?? '', reset: list.cursor_reset }; },
        monthOf: (row) => row.month, idOf: (row) => row.conversation_id, nameOf: titleOf,
        remove: (id) => actions.remove(id, month), causeOf: (error) => failureText(error, 'The request could not be completed.'),
      });
      if (openRef.current) setMonthResult(result);
      await Promise.all([load(), actions.refreshCatalogAfterDelete()]);
    } finally { setMonthBusy(false); }
  };
  return <div className="archivedConversations">
    <button type="button" className="archivedConversations__toggle target-size" aria-expanded={open}
      onClick={toggle}>{open ? 'Hide archived' : 'Archived…'}</button>
    {open && monthResult && <p className="archivedConversations__result" role="status">{monthResult}</p>}
    {open && rows !== null && (rows.length === 0 ? <p className="conversationWorkflowControls__empty" role="status">No archived conversations.</p>
      : <div role="list" aria-label="Archived conversations">
        {groupByMonth(rows, (row) => row.month).map((group) => <div key={group.month} role="listitem" className="archiveMonth">
          <ArchiveMonthHeader month={group.month} shown={group.rows.length} noun="archived chats" disabled={loading || monthBusy} onDelete={removeMonth} />
          <div role="list" aria-label={`Archived conversations of ${group.month}`}>
            {group.rows.map((row) => {
              const title = titleOf(row);
              return <div key={row.conversation_id} role="listitem" className="archivedConversations__row">
                <span className="archivedConversations__title">{title}</span>
                <span className="archivedConversations__meta">{row.kind}</span>
                {row.archived_at && <span className="archivedConversations__meta">Archived <time dateTime={row.archived_at}>{new Date(row.archived_at).toLocaleDateString()}</time></span>}
                <button type="button" className="conversationRowActions__button target-size" aria-label={`Unarchive ${title}`} onClick={() => void unarchive(row.conversation_id)}>Unarchive</button>
                <DeleteWithConfirm title={title} onDelete={() => remove(row)} onFailed={onFailed} />
              </div>;
            })}
          </div>
        </div>)}
        {cursor && <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load(cursor)}>Load more archived conversations</button>}
      </div>)}
    {open && <button type="button" className="conversationRowActions__button target-size" disabled={loading} onClick={() => void load()}>Refresh archived conversations</button>}
  </div>;
}
