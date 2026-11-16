import { useEffect, useRef, useState } from 'react';
import type { KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent, ReactElement } from 'react';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { BrowserTrailClear } from './BrowserTrailClear';
import { trailEntries, type TrailEntry, type TrailKind } from './browserTrailEntries';
import './BrowserTrail.css';

export interface BrowserTrailProps {
  readonly state: BrowserViewState;
  readonly answer?: BrowserAnswerState | null;
  readonly agentLabel?: (standingAgentId: string | undefined) => string | undefined;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly navigationDisabled: boolean;
  readonly collapsed: boolean;
  readonly width: number;
  readonly maxWidth: number;
  readonly onToggle: () => void;
  readonly onWidthChange: (width: number) => void;
  readonly onWidthCommit: (width: number) => void;
}

function Icon({ kind }: { readonly kind: TrailKind }): ReactElement {
  if (kind === 'agent') return <svg viewBox="0 0 14 14" aria-hidden="true"><rect x="2.4" y="4.6" width="9.2" height="6.4" rx="1.8" /><path d="M7 2v2.6" /></svg>;
  if (kind === 'ask') return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="m7 1.5 1.4 4.1L12.5 7l-4.1 1.4L7 12.5 5.6 8.4 1.5 7l4.1-1.4L7 1.5Z" /></svg>;
  return <svg viewBox="0 0 14 14" aria-hidden="true"><circle cx="7" cy="7" r="5.2" /><path d="M1.9 5.6h10.2M1.9 8.4h10.2M7 1.8c-1.5 2.9-1.5 7.5 0 10.4M7 1.8c1.5 2.9 1.5 7.5 0 10.4" /></svg>;
}

function HideIcon(): ReactElement {
  return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M10 3 5 8l5 5" /></svg>;
}

const unnamed = (): undefined => undefined;

export function BrowserTrail({ state, answer, agentLabel = unnamed, onAction, navigationDisabled, collapsed, width, maxWidth, onToggle, onWidthChange, onWidthCommit }: BrowserTrailProps): ReactElement {
  const entries = trailEntries(state, answer, agentLabel);
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const cleanupDrag = useRef<(() => void) | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const [announcement, setAnnouncement] = useState('');
  // History edits need an attached target to send, not human input ownership: they touch no page.
  const editDisabled = !state.attached || state.target_id === null || state.generation === null;
  // The announcement waits for the host's refreshed history to show the removal, so a refused edit is never announced as done.
  const pendingRemoval = useRef<{ readonly url: string | null; readonly text: string } | null>(null);
  useEffect(() => {
    const pending = pendingRemoval.current;
    if (pending === null || (pending.url === null ? state.history.length !== 0 : state.history.some((entry) => entry.url === pending.url))) return;
    pendingRemoval.current = null; setAnnouncement(pending.text);
  }, [state.history]);
  const removePage = (url: string, title: string): void => {
    pendingRemoval.current = { url, text: `Removed ${title} from history.` }; onAction('history_remove', url); listRef.current?.focus();
  };
  useEffect(() => () => cleanupDrag.current?.(), []);
  const resizeStart = (event: ReactPointerEvent<HTMLDivElement>): void => {
    event.preventDefault();
    const startX = event.clientX;
    const startWidth = width;
    let currentWidth = startWidth;
    const handle = event.currentTarget;
    handle.focus({ preventScroll: true });
    cleanupDrag.current?.();
    handle.setPointerCapture(event.pointerId);
    const move = (moveEvent: globalThis.PointerEvent) => {
      currentWidth = startWidth + moveEvent.clientX - startX;
      onWidthChange(currentWidth);
    };
    const stop = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', stop);
      window.removeEventListener('pointercancel', stop);
      handle.removeEventListener('lostpointercapture', stop);
      cleanupDrag.current = null;
      onWidthCommit(currentWidth);
    };
    cleanupDrag.current = stop;
    handle.addEventListener('lostpointercapture', stop, { once: true });
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', stop);
    window.addEventListener('pointercancel', stop);
  };
  const resizeKey = (event: ReactKeyboardEvent<HTMLDivElement>): void => {
    if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') { event.preventDefault(); const next = width + (event.key === 'ArrowRight' ? 8 : -8); onWidthChange(next); onWidthCommit(next); }
    else if (event.key === 'Home') { event.preventDefault(); onWidthChange(180); onWidthCommit(180); }
    else if (event.key === 'End') { event.preventDefault(); onWidthChange(maxWidth); onWidthCommit(maxWidth); }
  };
  const toggleAgent = (id: string): void => setExpanded((previous) => {
    const next = new Set(previous);
    if (!next.delete(id)) next.add(id);
    return next;
  });
  const row = (entry: TrailEntry, nested: boolean): ReactElement => {
    const answerSelectable = entry.answerId !== undefined && answer !== null && answer !== undefined;
    const open = entry.kind === 'agent' && expanded.has(entry.id);
    const onClick = (): void => {
      if (entry.kind === 'agent') toggleAgent(entry.id);
      else if (entry.kind === 'page' && entry.url !== undefined) {
        if (answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined) answer.onSelectAnswer('');
        onAction('navigate', entry.url);
      }
      else if (answerSelectable) answer?.onSelectAnswer(entry.answerId ?? '');
    };
    return <div className={`browser-trail__row${nested ? ' browser-trail__row--nested' : ''}`} key={entry.id}><button type="button" className={`browser-trail__item browser-trail__item--${entry.kind}${entry.active ? ' browser-trail__item--active' : ''}`}
      onClick={onClick} disabled={entry.kind === 'page' ? navigationDisabled : entry.kind === 'ask' && !answerSelectable} aria-current={entry.active && entry.kind !== 'agent' ? 'page' : undefined}
      aria-expanded={entry.kind === 'agent' ? open : undefined}>
      <span className="browser-trail__icon"><Icon kind={entry.kind} /></span>
      <span className="browser-trail__copy"><strong>{entry.title}</strong><small className="browser-trail__time" title={entry.url}>{entry.meta}</small></span>
    </button>{entry.kind === 'page' && entry.url !== undefined && <button type="button" className="browser-trail__remove target-size" disabled={editDisabled}
      aria-label={`Remove ${entry.title} from history`} title="Remove this page from history" onClick={() => removePage(entry.url ?? '', entry.title)}>×</button>}</div>;
  };
  return <aside className={`browser-trail${collapsed ? ' browser-trail--collapsed' : ''}`} aria-label="Browser trail" aria-hidden={collapsed}>
    <header className="browser-trail__header"><span>TRAIL</span><BrowserTrailClear disabled={editDisabled} empty={state.history.length === 0} onAction={(action) => { pendingRemoval.current = { url: null, text: 'History cleared.' }; onAction(action); listRef.current?.focus(); }} /><span className="browser-trail__day">Today</span><button type="button" className="browser-trail__toggle browser-trail__hide target-size" aria-label="Hide history" title="Hide history" onClick={onToggle}><HideIcon /></button></header>
    <div className="browser-trail__list" ref={listRef} tabIndex={-1}>
      {entries.length === 0 && <p className="browser-trail__empty">Nothing yet today.</p>}
      {entries.map((entry) => entry.kind === 'agent' && expanded.has(entry.id)
        ? <div key={entry.id}>{row(entry, false)}{(entry.pages ?? []).map((page) => row(page, true))}</div> : row(entry, false))}
    </div>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
    {!collapsed && <div className="browser-trail__resize" role="separator" tabIndex={0} aria-label="Resize browser history" aria-orientation="vertical" aria-valuemin={180} aria-valuemax={maxWidth} aria-valuenow={width} onPointerDown={resizeStart} onKeyDown={resizeKey} />}
  </aside>;
}

export default BrowserTrail;
