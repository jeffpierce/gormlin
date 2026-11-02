import { useEffect, useRef, useState } from 'react';
import type { KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent, ReactElement } from 'react';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { BrowserTrailClear } from './BrowserTrailClear';
import './BrowserTrail.css';

type TrailKind = 'page' | 'question' | 'answer';
type TrailEntry = { readonly id: string; readonly kind: TrailKind; readonly title: string; readonly meta: string; readonly source?: string; readonly url?: string; readonly answerId?: string; readonly timestamp: string | null; readonly active: boolean; readonly sequence: number };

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
  if (kind === 'question') return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="M3 3.2h8a1.6 1.6 0 0 1 1.6 1.6v3.2A1.6 1.6 0 0 1 11 9.6H7.2l-2.4 1.8V9.6H3A1.6 1.6 0 0 1 1.4 8V4.8A1.6 1.6 0 0 1 3 3.2Z" /><path d="M5.6 5.6a1.5 1.5 0 1 1 2.6 1c-.7.6-1.3.6-1.3 1.5M6.9 9.1h.1" /></svg>;
  if (kind === 'answer') return <svg viewBox="0 0 14 14" aria-hidden="true"><path d="m7 1.5 1.4 4.1L12.5 7l-4.1 1.4L7 12.5 5.6 8.4 1.5 7l4.1-1.4L7 1.5Z" /></svg>;
  return <svg viewBox="0 0 14 14" aria-hidden="true"><circle cx="7" cy="7" r="5.2" /><path d="M1.9 5.6h10.2M1.9 8.4h10.2M7 1.8c-1.5 2.9-1.5 7.5 0 10.4M7 1.8c1.5 2.9 1.5 7.5 0 10.4" /></svg>;
}

function timeLabel(value: string | null): string {
  if (value === null) return 'time not observed';
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? 'time not observed' : date.toLocaleString([], { year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}
function hostLabel(url: string): string {
  try { return new URL(url).host || url; } catch { return url; }
}
function meaningfulTitle(title: string, url: string): string {
  const trimmed = title.trim();
  return trimmed !== '' && trimmed !== url ? trimmed : '';
}
function entriesFor(state: BrowserViewState, answer: BrowserAnswerState | null | undefined): TrailEntry[] {
  const answerSelected = answer?.activeAnswerId !== null && answer?.activeAnswerId !== undefined;
  let activePageAssigned = false;
  const pageGroups = new Map<string, { ids: Set<string>; title: string; titleAt: number; latest: string | null; latestAt: number; first: number }>();
  const seenPageIDs = new Set<string>();
  state.history.forEach((page, index) => {
    if (seenPageIDs.has(page.id)) return;
    seenPageIDs.add(page.id);
    const existing = pageGroups.get(page.url);
    const group = existing ?? { ids: new Set<string>(), title: '', titleAt: -Infinity, latest: null, latestAt: -Infinity, first: index };
    group.ids.add(page.id);
    const observedAt = Date.parse(page.observed_at);
    const validObservedAt = Number.isNaN(observedAt) ? -Infinity : observedAt;
    if (validObservedAt > group.latestAt) { group.latestAt = validObservedAt; group.latest = Number.isFinite(validObservedAt) ? page.observed_at : null; }
    const title = meaningfulTitle(page.title, page.url);
    if (title !== '' && validObservedAt >= group.titleAt) { group.title = title; group.titleAt = validObservedAt; }
    pageGroups.set(page.url, group);
  });
  const entries: TrailEntry[] = [...pageGroups.entries()].map(([url, group]) => {
    const active = !answerSelected && state.url === url && !activePageAssigned;
    if (active) activePageAssigned = true;
    return { id: `page:${url}`, kind: 'page', title: group.title || url, meta: `Visits: ${group.ids.size} · Last visited`, source: hostLabel(url), url, timestamp: group.latest, active, sequence: group.first };
  });
  answer?.tabs.slice().reverse().forEach((item, index) => {
    const timestamp = item.createdAt !== '' ? item.createdAt : null;
    const prompt = item.prompt !== '' ? item.prompt : (item.answerId === answer.answerId ? answer.prompt : '');
    entries.push({ id: `question:${item.answerId}`, kind: 'question', title: prompt || 'Question not observed', meta: 'question', answerId: item.answerId, timestamp, active: false, sequence: index * 2 });
    entries.push({ id: `answer:${item.answerId}`, kind: 'answer', title: 'Generated answer', meta: 'Generated answer', source: item.observedURL || 'source not observed', url: item.observedURL, answerId: item.answerId, timestamp, active: answer.activeAnswerId === item.answerId, sequence: index * 2 + 1 });
  });
  return entries.sort((left, right) => {
    if (left.timestamp !== null && right.timestamp !== null) {
      const delta = Date.parse(right.timestamp) - Date.parse(left.timestamp);
      if (!Number.isNaN(delta) && delta !== 0) return delta;
    }
    if (left.timestamp !== null && right.timestamp === null) return -1;
    if (left.timestamp === null && right.timestamp !== null) return 1;
    return left.sequence - right.sequence;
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
    <header className="browser-trail__header"><span>TRAIL</span><BrowserTrailClear disabled={editDisabled} empty={state.history.length === 0} onAction={(action) => { pendingRemoval.current = { url: null, text: 'History cleared.' }; onAction(action); listRef.current?.focus(); }} /><button type="button" className="browser-trail__toggle browser-trail__hide target-size" onClick={onToggle}>Hide history</button></header>
    <div className="browser-trail__list" ref={listRef} tabIndex={-1}>
      {entries.length === 0 && <p className="browser-trail__empty">No observed trail entries yet.</p>}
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
          <span className="browser-trail__copy"><strong>{entry.title}</strong>{entry.source !== undefined && <small className="browser-trail__source" title={entry.url}>{entry.source}</small>}<small className="browser-trail__time">{entry.meta} · {timeLabel(entry.timestamp)}</small></span>
        </button>{entry.kind === 'page' && entry.url !== undefined && <button type="button" className="browser-trail__remove target-size" disabled={editDisabled}
          aria-label={`Remove ${entry.title} from history`} title="Remove this page from history" onClick={() => removePage(entry.url ?? '', entry.title)}>×</button>}</div>;
      })}
    </div>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
    {!collapsed && <div className="browser-trail__resize" role="separator" tabIndex={0} aria-label="Resize browser history" aria-orientation="vertical" aria-valuemin={180} aria-valuemax={maxWidth} aria-valuenow={width} onPointerDown={resizeStart} onKeyDown={resizeKey} />}
  </aside>;
}

export default BrowserTrail;
