import { useEffect, useRef, useState } from 'react';
import type { KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent, ReactElement } from 'react';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { browserAnswerSources } from './browserAnswerSources';
import { BrowserTrailClear } from './BrowserTrailClear';
import './BrowserTrail.css';

type TrailKind = 'page' | 'ask';
type TrailEntry = { readonly id: string; readonly kind: TrailKind; readonly title: string; readonly meta: string; readonly url?: string; readonly answerId?: string; readonly timestamp: string | null; readonly active: boolean; readonly sequence: number };

export interface BrowserTrailProps {
  readonly state: BrowserViewState;
  readonly answer?: BrowserAnswerState | null;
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
  if (kind === 'ask') return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="m7 1.5 1.4 4.1L12.5 7l-4.1 1.4L7 12.5 5.6 8.4 1.5 7l4.1-1.4L7 1.5Z" /></svg>;
  return <svg viewBox="0 0 14 14" aria-hidden="true"><circle cx="7" cy="7" r="5.2" /><path d="M1.9 5.6h10.2M1.9 8.4h10.2M7 1.8c-1.5 2.9-1.5 7.5 0 10.4M7 1.8c1.5 2.9 1.5 7.5 0 10.4" /></svg>;
}

function HideIcon(): ReactElement {
  return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M10 3 5 8l5 5" /></svg>;
}

/** The time of day for a visit made today; the date and time for an older one. Empty when not observed. */
function timeLabel(value: string | null): string {
  if (value === null) return '';
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return '';
  return date.toDateString() === new Date().toDateString()
    ? date.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
    : date.toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}
function hostLabel(url: string): string {
  try { return new URL(url).host || url; } catch { return url; }
}
function meaningfulTitle(title: string, url: string): string {
  const trimmed = title.trim();
  return trimmed !== '' && trimmed !== url ? trimmed : '';
}
/** One row per history visit and per question asked, newest first. */
function entriesFor(state: BrowserViewState, answer: BrowserAnswerState | null | undefined): TrailEntry[] {
  const answerSelected = answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined;
  const seenPageIDs = new Set<string>();
  const pages: TrailEntry[] = state.history.filter((page) => {
    if (seenPageIDs.has(page.id)) return false;
    seenPageIDs.add(page.id);
    return true;
  }).map((page, index) => ({
    id: `page:${page.id}`, kind: 'page' as const, title: meaningfulTitle(page.title, page.url) || page.url,
    meta: [hostLabel(page.url), timeLabel(page.observed_at)].filter((part) => part !== '').join(' · '),
    url: page.url, timestamp: page.observed_at, active: false, sequence: index,
  }));
  const asks: TrailEntry[] = (answer?.tabs ?? []).map((item, index) => {
    const prompt = item.prompt !== '' ? item.prompt : (item.answerId === answer?.answerId ? answer?.prompt ?? '' : '');
    const sources = browserAnswerSources(item.text).length;
    const timestamp = item.createdAt !== '' ? item.createdAt : null;
    return {
      id: `ask:${item.answerId}`, kind: 'ask' as const, title: prompt || 'Question',
      meta: [item.authorLabel, timeLabel(timestamp), sources > 0 ? `${sources} ${sources === 1 ? 'source' : 'sources'}` : ''].filter((part) => part !== '').join(' · '),
      answerId: item.answerId, timestamp, active: answer?.activeAnswerId === item.answerId, sequence: pages.length + index,
    };
  });
  const sorted = [...pages, ...asks].sort((left, right) => {
    if (left.timestamp !== null && right.timestamp !== null) {
      const delta = Date.parse(right.timestamp) - Date.parse(left.timestamp);
      if (!Number.isNaN(delta) && delta !== 0) return delta;
    }
    if (left.timestamp !== null && right.timestamp === null) return -1;
    if (left.timestamp === null && right.timestamp !== null) return 1;
    return left.sequence - right.sequence;
  });
  // The page the browser is on is marked once: its newest visit.
  let activePageAssigned = false;
  return sorted.map((entry) => {
    if (entry.kind !== 'page' || answerSelected || activePageAssigned || entry.url !== state.url) return entry;
    activePageAssigned = true;
    return { ...entry, active: true };
  });
}

export function BrowserTrail({ state, answer, onAction, navigationDisabled, collapsed, width, maxWidth, onToggle, onWidthChange, onWidthCommit }: BrowserTrailProps): ReactElement {
  const entries = entriesFor(state, answer);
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
  return <aside className={`browser-trail${collapsed ? ' browser-trail--collapsed' : ''}`} aria-label="Browser trail" aria-hidden={collapsed}>
    <header className="browser-trail__header"><span>TRAIL</span><BrowserTrailClear disabled={editDisabled} empty={state.history.length === 0} onAction={(action) => { pendingRemoval.current = { url: null, text: 'History cleared.' }; onAction(action); listRef.current?.focus(); }} /><span className="browser-trail__day">Today</span><button type="button" className="browser-trail__toggle browser-trail__hide target-size" aria-label="Hide history" title="Hide history" onClick={onToggle}><HideIcon /></button></header>
    <div className="browser-trail__list" ref={listRef} tabIndex={-1}>
      {entries.length === 0 && <p className="browser-trail__empty">Nothing yet today.</p>}
      {entries.map((entry) => {
        const answerSelectable = entry.answerId !== undefined && answer !== null && answer !== undefined;
        const onClick = (): void => {
          if (entry.kind === 'page' && entry.url !== undefined) {
            if (answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined) answer.onSelectAnswer('');
            onAction('navigate', entry.url);
          }
          else if (answerSelectable) answer?.onSelectAnswer(entry.answerId ?? '');
        };
        return <div className="browser-trail__row" key={entry.id}><button type="button" className={`browser-trail__item browser-trail__item--${entry.kind}${entry.active ? ' browser-trail__item--active' : ''}`}
          onClick={onClick} disabled={entry.kind === 'page' ? navigationDisabled : !answerSelectable} aria-current={entry.active ? 'page' : undefined}>
          <span className="browser-trail__icon"><Icon kind={entry.kind} /></span>
          <span className="browser-trail__copy"><strong>{entry.title}</strong><small className="browser-trail__time" title={entry.url}>{entry.meta}</small></span>
        </button>{entry.kind === 'page' && entry.url !== undefined && <button type="button" className="browser-trail__remove target-size" disabled={editDisabled}
          aria-label={`Remove ${entry.title} from history`} title="Remove this page from history" onClick={() => removePage(entry.url ?? '', entry.title)}>×</button>}</div>;
      })}
    </div>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
    {!collapsed && <div className="browser-trail__resize" role="separator" tabIndex={0} aria-label="Resize browser history" aria-orientation="vertical" aria-valuemin={180} aria-valuemax={maxWidth} aria-valuenow={width} onPointerDown={resizeStart} onKeyDown={resizeKey} />}
  </aside>;
}

export default BrowserTrail;
