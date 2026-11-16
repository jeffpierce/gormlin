import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { RetainedDispatch } from '../recovery/OrphanRecoveryPanel';
import './ConversationWorkflowControls.css';
import { useRovingTabIndex } from '../primitives/focus';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import { busyControlProps } from '../primitives/keyboard/busyActivation';
import { typedErrorOf } from './transcriptModel';
import { failureCode, failureSentence } from './failureSentence';
import type { ConversationArchiveActions } from './useConversationArchive';
import { ConversationRowActions } from './ConversationRowActions';
import { ArchivedConversations } from './ArchivedConversations';
import { conversationRowDetail, conversationRowMeta } from './conversationRowMeta';

export interface ConversationWorkflowControlsProps {
  readonly catalog: readonly ConversationCatalogEntry[]; readonly activeId: string | null;
  readonly onResume: (conversationId: string) => void; readonly onNew: () => void; readonly onPromote: () => void;
  readonly onRename: (conversationId: string, expectedMetadataRevision: number, title: string) => Promise<void>;
  readonly dispatches?: readonly RetainedDispatch[];
  readonly onRepository?: (conversationId: string) => void;
  /** Archive, delete and the archived list. */
  readonly archive?: ConversationArchiveActions;
}
export interface ConversationWorkflowControlsHandle { readonly openSearch: () => void; }

export const ConversationWorkflowControls = forwardRef<ConversationWorkflowControlsHandle, ConversationWorkflowControlsProps>(function ConversationWorkflowControls({ catalog, activeId, onResume, onNew, onPromote, onRename, onRepository, archive, dispatches = [] }, ref) {
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [edit, setEdit] = useState<{ id: string; revision: number; draft: string } | null>(null);
  const [moreFor, setMoreFor] = useState<string | null>(null);
  const [renameBusy, setRenameBusy] = useState(false);
  const [renameError, setRenameError] = useState<string | null>(null);
  const detailsRef = useRef<HTMLDivElement | null>(null);
  const summaryRef = useRef<HTMLButtonElement | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);
  const renameInputRef = useRef<HTMLInputElement | null>(null);
  useImperativeHandle(ref, () => ({ openSearch: () => { setOpen(true); requestAnimationFrame(() => searchRef.current?.focus()); } }), []);
  const close = () => { setMoreFor(null); setOpen(false); setEdit(null); setRenameError(null); summaryRef.current?.focus(); };
  const selectConversation = (id: string) => { if (id !== '') { onResume(id); close(); } };
  const startRename = (entry: ConversationCatalogEntry) => {
    setMoreFor(null);
    setEdit({ id: entry.conversation_id, revision: entry.metadata_revision, draft: entry.title });
    setRenameError(null);
    requestAnimationFrame(() => { renameInputRef.current?.focus(); renameInputRef.current?.select(); });
  };
  const cancelRename = () => { setEdit(null); setRenameError(null); requestAnimationFrame(() => searchRef.current?.focus()); };
  const saveRename = async () => {
    if (edit === null || renameBusy) return;
    const title = edit.draft.trim();
    if (!title || title.length > 200) { setRenameError('Enter a title from 1 to 200 characters.'); return; }
    setRenameBusy(true); setRenameError(null);
    try {
      await onRename(edit.id, edit.revision, title);
      setEdit(null); requestAnimationFrame(() => searchRef.current?.focus());
    } catch (error) {
      const typed = typedErrorOf(error);
      setRenameError(typed?.message ?? (error instanceof Error ? error.message : 'Rename failed. Refresh saved conversations and try again.'));
    } finally { setRenameBusy(false); }
  };
  const activeEntry = catalog.find((entry) => entry.conversation_id === activeId);
  const activeIsMain = activeEntry?.is_current_agent_main === true;
  const activeTitle = activeEntry?.title || '';
  const savedConversations = catalog.filter((entry) => !entry.spawned_child);
  const visible = savedConversations.filter((entry) => `${entry.title} ${entry.conversation_id}`.toLowerCase().includes(query.trim().toLowerCase()));
  const roving = useRovingTabIndex<HTMLButtonElement>({ itemCount: visible.length, orientation: 'vertical' });
  useEffect(() => {
    if (!open) return;
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && !detailsRef.current?.contains(event.target)) { setOpen(false); setEdit(null); setRenameError(null); }
    };
    const dismissOnEscape = (event: KeyboardEvent) => {
      // Esc that cancels an input method's composition in the search or rename box keeps the picker and the rename.
      if (inputMethodOwnsKey(event, 'conversation_picker', 'shell') || event.key !== 'Escape') return;
      event.preventDefault();
      event.stopPropagation();
      if (renameBusy) return;
      if (edit !== null) cancelRename(); else close();
    };
    document.addEventListener('pointerdown', dismiss);
    document.addEventListener('keydown', dismissOnEscape, true);
    return () => {
      document.removeEventListener('pointerdown', dismiss);
      document.removeEventListener('keydown', dismissOnEscape, true);
    };
  }, [open, edit, renameBusy]);
  useEffect(() => {
    const describe = (event: PointerEvent | MouseEvent) => {
      const target = event.target instanceof Element ? event.target : null;
      const insidePicker = Boolean(target?.closest('[data-session-picker], .gormlinTopBar__conversationPicker'));
      const summary = summaryRef.current;
      const rect = summary?.getBoundingClientRect();
      const targetMin = summary ? Number.parseFloat(window.getComputedStyle(summary).getPropertyValue('--target-size-min')) || 0 : 0;
      const targetWidth = rect ? Math.max(rect.width, targetMin) : 0;
      const targetHeight = rect ? Math.max(rect.height, targetMin) : 0;
      const inSummaryTarget = rect !== undefined && event.clientX >= rect.left - (targetWidth - rect.width) / 2
        && event.clientX <= rect.right + (targetWidth - rect.width) / 2
        && event.clientY >= rect.top - (targetHeight - rect.height) / 2
        && event.clientY <= rect.bottom + (targetHeight - rect.height) / 2;
      if (!insidePicker && !inSummaryTarget) return;
      const className = typeof target?.className === 'string' ? target.className.split(/\s+/).filter(Boolean).slice(0, 4).join('.') : '';
      recordDiagnosticMetadata('conversation-picker.pointer', {
        event: event.type,
        inside_picker: insidePicker,
        target_tag: target?.tagName.toLowerCase() ?? 'not_reported',
        target_id: target?.id.slice(0, 80) ?? '',
        target_class: className.slice(0, 120),
        client_x: event.clientX,
        client_y: event.clientY,
        phase: event.eventPhase,
      });
    };
    window.addEventListener('pointerdown', describe, true);
    window.addEventListener('click', describe, true);
    return () => {
      window.removeEventListener('pointerdown', describe, true);
      window.removeEventListener('click', describe, true);
    };
  }, []);
  const togglePicker = () => { const next = !open; setOpen(next); recordDiagnosticMetadata('conversation-picker.summary-click', { open_before: open, open_after: next }); };
  return <div ref={detailsRef} data-browser-overlay="conversation-picker" className={`conversationWorkflowControls gormlinTopBar__conversationPicker${open ? ' conversationWorkflowControls--open' : ''}`}
    onKeyDown={(event) => { if (!inputMethodOwnsKey(event, 'conversation_picker', 'shell') && event.key === 'Escape' && open) { event.preventDefault(); event.stopPropagation(); close(); } }}>
    <button ref={summaryRef} type="button" className="conversationWorkflowControls__summary target-size" data-session-picker="" aria-label={`All conversations, ${savedConversations.length} saved${activeTitle ? `, current: ${activeTitle}` : ''}`} title={activeTitle ? `Current conversation: ${activeTitle}` : undefined} aria-expanded={open} aria-controls="conversation-workflow-menu" onClick={togglePicker}>
      <svg width="14" height="14" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true"><path d="M2.6 4.6h12.8M2.6 9h12.8M2.6 13.4h7" /></svg>
      {/* Split shell: the chat tab strip names the conversation, so the pill reads "All conversations". Compact shell has no strip, so the pill names the current one. */}
      <span className="conversationWorkflowControls__summaryTitle conversationWorkflowControls__summaryAll">All conversations</span>
      <span className="conversationWorkflowControls__summaryTitle conversationWorkflowControls__summaryCurrent">{activeTitle || 'All conversations'}</span>
      <span className="conversationWorkflowControls__count">{savedConversations.length}</span>
      <span className="conversationWorkflowControls__chevron" aria-hidden="true" />
    </button>
    {open && <div id="conversation-workflow-menu" className="conversationWorkflowControls__menu" data-browser-overlay-rect="conversation-picker" aria-label="Saved conversations">
      <div className="conversationWorkflowControls__menuHeading"><span>Saved conversations</span><span>{savedConversations.length}</span></div>
      <input ref={searchRef} className="conversationWorkflowControls__search gormlin-focus-ring" type="search" value={query} onChange={(event) => { setQuery(event.target.value); setEdit(null); setRenameError(null); }} placeholder="Search conversation titles" aria-label="Search conversation titles"
        onKeyDown={(event) => { if (!inputMethodOwnsKey(event, 'conversation_picker', 'shell') && event.key === 'ArrowDown' && visible.length) { event.preventDefault(); roving.focusItem(0); } }} />
      <div className="conversationWorkflowControls__actions">
        <button type="button" onClick={() => { onNew(); close(); }} aria-label="New prime conversation" title="Create a new conversation on the prime standing route">New</button>
        <button type="button" onClick={onPromote} disabled={activeId === null || activeIsMain} aria-label="Make selected conversation its agent’s Main" title={activeIsMain ? "This conversation already is its agent’s Main." : undefined}>Make Main</button>
        {onRepository && <button type="button" disabled={activeId === null} onClick={() => { close(); if (activeId) onRepository(activeId); }}>Repository…</button>}
      </div>
      {renameError && <p className="conversationWorkflowControls__error" role="alert" title={failureCode(renameError)}>{failureSentence(renameError)}</p>}
      {savedConversations.length === 0 ? <p className="conversationWorkflowControls__empty" role="status">No saved conversations observed yet.</p> : visible.length === 0 ? <p className="conversationWorkflowControls__empty" role="status">No saved conversation matches “{query}”.</p> : (
        <div className="conversationWorkflowControls__list" role="list" aria-label="Saved conversations">
          {visible.map((entry, index) => <div key={entry.conversation_id} role="listitem" className="conversationWorkflowControls__item">
            {edit?.id === entry.conversation_id ? <form className="conversationWorkflowControls__rename" onSubmit={(event) => { event.preventDefault(); void saveRename(); }}>
              {/* While the rename saves, the field and both buttons keep the keyboard and ignore activation. */}
              <input ref={renameInputRef} className="conversationWorkflowControls__renameInput gormlin-focus-ring" aria-label={`Rename ${entry.title || 'conversation'}`} value={edit.draft} maxLength={200} readOnly={renameBusy} aria-busy={renameBusy || undefined} onChange={(event) => setEdit({ ...edit, draft: event.target.value })} />
              <button type="submit" disabled={!renameBusy && !edit.draft.trim()} {...busyControlProps(renameBusy)} aria-label={`Save name for ${entry.title || 'conversation'}`}>Save</button>
              <button type="button" {...busyControlProps(renameBusy)} onClick={cancelRename}>Cancel</button>
            </form> : <>
              <button {...roving.getItemProps(index)} type="button" aria-current={entry.conversation_id === activeId ? 'true' : undefined} className="conversationWorkflowControls__row target-size" onClick={() => selectConversation(entry.conversation_id)}>
                <span className="conversationWorkflowControls__rowTitle">{entry.title || `Conversation ${entry.conversation_id.slice(0, 8)}`}</span>
                <span className="conversationWorkflowControls__rowMeta" title={conversationRowDetail(entry)}>{conversationRowMeta(entry, Date.now())}</span>
              </button>
              <button type="button" className="conversationWorkflowControls__more target-size" aria-label={`More actions for ${entry.title || `Conversation ${entry.conversation_id.slice(0, 8)}`}`} aria-expanded={moreFor === entry.conversation_id} title="Rename, archive or delete" onClick={() => setMoreFor(moreFor === entry.conversation_id ? null : entry.conversation_id)}>…</button>
              {moreFor === entry.conversation_id && <span className="conversationWorkflowControls__itemActions" role="group" aria-label={`Actions for ${entry.title || 'conversation'}`}>
              <button type="button" className="conversationWorkflowControls__renameButton target-size" aria-label={`Rename ${entry.title || `Conversation ${entry.conversation_id.slice(0, 8)}`}`} onClick={() => startRename(entry)}>Rename</button>
              {archive && <ConversationRowActions title={entry.title || `Conversation ${entry.conversation_id.slice(0, 8)}`} onFailed={setRenameError}
                onArchive={async () => { setRenameError(null); await archive.archive(entry.conversation_id); }}
                onDelete={async () => { setRenameError(null); await archive.remove(entry.conversation_id); }} />}
              </span>}
            </>}
          </div>)}
        </div>
      )}
      {archive && <ArchivedConversations actions={archive} onFailed={setRenameError} />}
      {dispatches.length > 0 ? <details className="conversationWorkflowControls__retained"><summary>Retained work</summary>{dispatches.map((dispatch) => <p key={dispatch.operation_id} role="status" title={`Operation ${dispatch.operation_id} · state ${dispatch.state}`}>{activeEntry?.title || 'This conversation'} · {dispatch.active ? 'possibly active' : 'not active'}</p>)}</details> : null}
    </div>}
  </div>;
});
