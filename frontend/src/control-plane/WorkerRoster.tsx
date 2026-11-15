import { CodedMessage } from '../shell/CodedMessage';
import { ChipChevron } from '../shell/ChipChevron';
import { useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import { useWorkerRoster } from './useWorkerRoster';
import type { HostClient } from '../bridge/client';
import { workerRosterWaitText, type RosterRouteName } from './workerRosterWait';
import { opState } from './boardWork';
import './workerRoster.css';

/** The state in words: the qualifier when the vocabulary word needs one ("waiting for you", "stopping"), else the word. */
const stateWords = (state: string): string => { const shown = opState(state); return shown.note ?? shown.state.word; };

/** Error code, phase and underlying cause: technical detail for the title, never the first words on screen. */
const errorDetail = (error: NonNullable<WorkerRosterRow['error']>): string =>
  `${error.code} · ${error.phase}${error.underlying_cause.message ? ` · ${error.underlying_cause.source}: ${error.underlying_cause.message}` : ''}`;

export function WorkerRoster({ client, enabled, onOpenConversation, parentConversationId, onRename, routeName }: { client: HostClient; enabled: boolean; onOpenConversation: (id: string) => Promise<void>; parentConversationId?: string; onRename?: (id: string, revision: number, title: string) => Promise<void>; routeName?: RosterRouteName }) {
  const model = useWorkerRoster(client, enabled, parentConversationId);
  const detailsRef = useRef<HTMLDetailsElement | null>(null);
  const summaryRef = useRef<HTMLElement | null>(null);
  const contentRef = useRef<HTMLElement | null>(null);
  const lastGeometryRef = useRef('');
  const [open, setOpen] = useState(false);
  const [edit, setEdit] = useState<{ readonly originId: string; readonly conversationId: string; readonly revision: number; readonly title: string } | null>(null);
  const [renameError, setRenameError] = useState('');

  useLayoutEffect(() => { setEdit(null); setRenameError(''); }, [parentConversationId]);

  useLayoutEffect(() => {
    const details = detailsRef.current;
    if (!open || !details) return;
    const ancestors: HTMLDetailsElement[] = [];
    for (let parent = details.parentElement; parent; parent = parent.parentElement) {
      if (parent instanceof HTMLDetailsElement) ancestors.push(parent);
    }
    const closeWithParent = () => {
      if (ancestors.every((ancestor) => ancestor.open)) return;
      details.open = false;
      setOpen(false);
    };
    for (const ancestor of ancestors) ancestor.addEventListener('toggle', closeWithParent);
    closeWithParent();
    return () => { for (const ancestor of ancestors) ancestor.removeEventListener('toggle', closeWithParent); };
  }, [open]);

  useLayoutEffect(() => {
    if (!open) return;
    const position = () => {
      const anchor = summaryRef.current?.getBoundingClientRect();
      const content = contentRef.current;
      if (!anchor || !content) return;
      const margin = 16, gap = 8;
      const viewportWidth = window.innerWidth, viewportHeight = window.innerHeight;
      const width = Math.max(0, Math.min(544, viewportWidth - margin * 2));
      const maxHeight = Math.max(0, Math.min(480, viewportHeight - margin * 2));
      content.style.width = String(width) + 'px';
      content.style.maxHeight = String(maxHeight) + 'px';
      const height = Math.min(content.scrollHeight, maxHeight);
      const left = Math.max(margin, Math.min(anchor.left, viewportWidth - width - margin));
      let top = anchor.top - gap - height;
      if (top < margin) top = anchor.bottom + gap;
      top = Math.max(margin, Math.min(top, viewportHeight - height - margin));
      content.style.left = String(left) + 'px';
      content.style.top = String(top) + 'px';
      const rect = content.getBoundingClientRect();
      const geometry = [anchor.left, anchor.top, anchor.right, anchor.bottom, rect.left, rect.top, rect.width, rect.height].map(Math.round).join(',');
      if (geometry !== lastGeometryRef.current) {
        lastGeometryRef.current = geometry;
        recordDiagnosticMetadata('worker-roster.position', {
          anchor_left: Math.round(anchor.left), anchor_top: Math.round(anchor.top), anchor_right: Math.round(anchor.right), anchor_bottom: Math.round(anchor.bottom),
          panel_left: Math.round(rect.left), panel_top: Math.round(rect.top), panel_width: Math.round(rect.width), panel_height: Math.round(rect.height),
          visible_client_rects: content.getClientRects().length, viewport_width: viewportWidth, viewport_height: viewportHeight,
          offset_parent: content.offsetParent?.tagName.toLowerCase() ?? 'none', overflow_x: getComputedStyle(content.parentElement ?? document.body).overflowX,
        });
      }
    };
    position();
    // The panel is portaled to the end of the page, so focus moves into it rather than waiting for Tab to reach it.
    if (detailsRef.current?.open) contentRef.current?.focus({ preventScroll: true });
    window.addEventListener('resize', position);
    window.addEventListener('scroll', position, true);
    const viewport = window.visualViewport;
    viewport?.addEventListener('resize', position);
    viewport?.addEventListener('scroll', position);
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(position);
    if (summaryRef.current) observer?.observe(summaryRef.current);
    if (contentRef.current) observer?.observe(contentRef.current);
    const closeOnEscape = (event: KeyboardEvent) => {
      // Esc that cancels an input method's composition in the title box keeps the panel and the rename.
      if (inputMethodOwnsKey(event, 'worker_roster', 'board') || event.key !== 'Escape') return;
      event.preventDefault();
      event.stopPropagation();
      if (detailsRef.current) detailsRef.current.open = false;
      setOpen(false);
      summaryRef.current?.focus();
    };
    document.addEventListener('keydown', closeOnEscape, true);
    return () => {
      window.removeEventListener('resize', position);
      window.removeEventListener('scroll', position, true);
      viewport?.removeEventListener('resize', position);
      viewport?.removeEventListener('scroll', position);
      document.removeEventListener('keydown', closeOnEscape, true);
      observer?.disconnect();
    };
  }, [open]);

  const activeCount = model.rows.filter((row) => ['admitted', 'queued', 'running', 'operator_wait', 'cancelling'].includes(row.state)).length;
  const title = parentConversationId ? 'Child agents' : 'Spawned workers';
  const waitingCount = model.rows.filter((row) => workerRosterWaitText(row.provider_wait, routeName)).length;
  const countLabel = model.error ? 'Status unavailable' : model.loaded ? `${activeCount} active shown${waitingCount ? ` · ${waitingCount} waiting on provider` : ''}` : 'Checking…';
  const rosterLabel = model.error ? `${title}, status unavailable` : model.loaded ? `${title}, ${activeCount} active among ${model.rows.length} shown` : `${title}, ${countLabel}`;
  const canStop = (row: WorkerRosterRow) => row.state === 'admitted' || Boolean(!row.finished_at && row.operation_id && ['unavailable','queued','running','operator_wait','cancelling'].includes(row.state));
  const saveRename = async () => {
    if (!edit || !onRename) return;
    const title = edit.title.trim();
    if (!title || title.length > 200) { setRenameError('Enter a title from 1 to 200 characters.'); return; }
    try { await onRename(edit.conversationId, edit.revision, title); setEdit(null); setRenameError(''); }
    catch (cause) { setRenameError(cause instanceof Error ? cause.message : 'The child title could not be saved. Refresh the child list and try again.'); }
  };
  /** Tab past the panel's last control, or Shift+Tab before its first, returns to the summary that opened it. */
  const keepTabOrder = (event: ReactKeyboardEvent<HTMLElement>) => {
    if (event.key !== 'Tab') return;
    const controls = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled)'));
    const at = document.activeElement;
    const leaving = event.shiftKey ? at === event.currentTarget || at === controls[0] : controls.length === 0 || at === controls[controls.length - 1];
    if (!leaving) return;
    event.preventDefault();
    summaryRef.current?.focus();
  };
  return <>
    <details ref={detailsRef} data-browser-overlay="worker-roster" className="workerRoster" onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary ref={summaryRef} className="workerRoster__summary" aria-label={rosterLabel} aria-controls={open ? 'spawned-workers-panel' : undefined}>{title}<span>{countLabel}</span><ChipChevron /></summary>
    </details>
    {open && createPortal(<section ref={contentRef} id="spawned-workers-panel" data-browser-overlay="worker-roster-panel" data-browser-overlay-rect="worker-roster" className="workerRoster__content" aria-labelledby="spawned-workers-heading" tabIndex={-1} onKeyDown={keepTabOrder}>
      <div className="workerRoster__heading"><h2 id="spawned-workers-heading">{title}</h2><button type="button" onClick={() => void model.refresh()}>Refresh</button></div>
      {model.error && <div><p role="status">{model.error}</p><button type="button" onClick={model.dismissError}>Dismiss status</button></div>}
      {renameError && <p role="alert"><CodedMessage text={renameError} /></p>}
      {!model.loaded && !model.error && <p>Checking spawned workers…</p>}
      {model.loaded && model.rows.length === 0 && !model.error && <p>{parentConversationId ? 'No child agents have been retained for this conversation.' : 'No spawned workers have been retained.'}</p>}
      <ul>{model.rows.map((row) => <li key={row.work_origin_id} className="workerRoster__row">
        <div>{edit?.originId === row.work_origin_id ? <form onSubmit={(event) => { event.preventDefault(); void saveRename(); }}>
          <label>Child title<input autoFocus maxLength={200} value={edit.title} onChange={(event) => setEdit({ ...edit, title: event.target.value })} /></label>
          <button type="submit">Save title</button><button type="button" onClick={() => { setEdit(null); setRenameError(''); }}>Cancel</button>
        </form> : <strong>{row.title || row.standing_agent_id}</strong>}<span>{stateWords(row.state)} · {row.actual_model || row.requested_model || 'model not recorded'}{row.invocation_sequence ? ` · run ${row.invocation_sequence}` : ''}</span>{workerRosterNote(row) && <small>{workerRosterNote(row)}</small>}{workerRosterWaitText(row.provider_wait, routeName) && <small data-wait-reason={row.provider_wait?.reason} role="status">{workerRosterWaitText(row.provider_wait, routeName)}</small>}{row.error && <small title={errorDetail(row.error)}><CodedMessage text={row.error.message} /></small>}</div>
        <div className="workerRoster__actions"><button type="button" onClick={() => void onOpenConversation(row.current_target?.conversation_id ?? row.conversation_id)}>{row.current_target && row.current_target.conversation_id !== row.conversation_id ? 'Open continued chat' : 'Open'}</button>
          {row.parent_conversation_id && <button type="button" onClick={() => void onOpenConversation(row.parent_conversation_id)}>Parent</button>}
          {onRename && <button type="button" onClick={() => { setRenameError(''); setEdit({ originId: row.work_origin_id, conversationId: row.conversation_id, revision: row.metadata_revision, title: row.title }); }}>Rename</button>}
          {canStop(row) && <button type="button" disabled={Boolean(model.busy)} onClick={() => void model.stop(row)}>{model.busy === row.work_origin_id ? 'Requesting…' : 'Request stop'}</button>}
        </div>
      </li>)}</ul>
      {model.hasMore && <button type="button" disabled={model.loadingMore} onClick={() => void model.loadMore()}>{model.loadingMore ? 'Loading…' : 'Load more workers'}</button>}
    </section>, document.body)}
  </>;
}

function workerRosterNote(row: WorkerRosterRow): string {
  if (row.rollover_pending) return 'Context handoff in progress';
  switch (row.reason) {
    case 'producer_resource_missing': return 'Parent operation is not retained';
    case 'child_admitted_no_invocation': return 'Waiting for its first run';
    case 'no_live_observation': return 'Current activity could not be confirmed';
    case 'operator_stop_requested': return 'Stop requested';
    case 'operator_stopped_rollover_gap': return 'Stopped during context handoff';
    case 'retained_pre_admission_stop': return 'Stopped before it began';
    default: return '';
  }
}
