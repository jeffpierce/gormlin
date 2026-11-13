import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserFind } from './browserClient';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import './BrowserPanels.css';

export interface BrowserFindBarProps {
  readonly find: BrowserFind | null;
  /** Bumps each time Ctrl+F asks for the bar, so a repeat press refocuses it. */
  readonly focusRequest: number;
  readonly disabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly onClose: () => void;
}

/** Find in page: Enter and Shift+Enter step through matches, Esc closes. */
export function BrowserFindBar({ find, focusRequest, disabled, onAction, onClose }: BrowserFindBarProps): ReactElement {
  const [query, setQuery] = useState(find?.query ?? '');
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => { window.focus(); inputRef.current?.focus(); inputRef.current?.select(); }, [focusRequest]);
  const search = (text: string): void => {
    if (text === '') { onAction('stop_find'); return; }
    onAction('find', undefined, { query: text, forward: true, find_next: false });
  };
  const step = (forward: boolean): void => { if (query !== '') onAction('find', undefined, { query, forward, find_next: true }); };
  const summary = query === '' ? '' : find === null || find.query !== query ? '…' : find.count === 0 && find.done ? 'No matches' : `${find.active} of ${find.count}`;
  return <div className="browser-find" role="search" aria-label="Find in page" data-browser-overlay="find" data-browser-overlay-rect="find">
    <input ref={inputRef} value={query} placeholder="Find in page" spellCheck={false} disabled={disabled} aria-label="Find in page"
      onChange={(event) => { setQuery(event.target.value); search(event.target.value); }}
      onKeyDown={(event) => {
        if (inputMethodOwnsKey(event, 'find_bar', 'browser')) return; // the input method's Enter or Esc neither steps nor closes
        if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); onClose(); return; }
        if (event.key === 'Enter') { event.preventDefault(); step(!event.shiftKey); }
      }} />
    <span className="browser-find__count" role="status" aria-live="polite">{summary}</span>
    <button type="button" aria-label="Previous match" disabled={disabled || query === ''} onClick={() => step(false)}>Prev</button>
    <button type="button" aria-label="Next match" disabled={disabled || query === ''} onClick={() => step(true)}>Next</button>
    <button type="button" aria-label="Close find" onClick={onClose}>Close</button>
  </div>;
}

export default BrowserFindBar;
