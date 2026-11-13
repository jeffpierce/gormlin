import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserBookmark } from './browserClient';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { chordText } from './browserChord';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';
import './BrowserPanels.css';

export interface BrowserBookmarksProps {
  readonly bookmarks: readonly BrowserBookmark[];
  readonly disabled: boolean;
  readonly onClose: () => void;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

/** The saved pages (Ctrl+Shift+O, Cmd+Shift+O on macOS): open one in the current tab, or remove it. Newest first. */
export function BrowserBookmarks({ bookmarks, disabled, onClose, onAction }: BrowserBookmarksProps): ReactElement {
  const [filter, setFilter] = useState('');
  const [announcement, setAnnouncement] = useState('');
  const panelRef = useRef<HTMLElement>(null);
  const filterRef = useRef<HTMLInputElement>(null);
  const previousCount = useRef(bookmarks.length);
  useEffect(() => { filterRef.current?.focus(); }, []);
  useEffect(() => {
    if (bookmarks.length < previousCount.current) {
      setAnnouncement(`Bookmark removed. ${bookmarks.length} ${bookmarks.length === 1 ? 'bookmark' : 'bookmarks'} left.`);
      // The removed row held focus; keep it inside the panel.
      if (!panelRef.current?.contains(document.activeElement)) filterRef.current?.focus();
    }
    previousCount.current = bookmarks.length;
  }, [bookmarks.length]);
  const needle = filter.trim().toLowerCase();
  const shown = bookmarks.filter((b) => needle === '' || `${b.title} ${b.url}`.toLowerCase().includes(needle)).slice().reverse();
  return <section ref={panelRef} className="browser-bookmarks" aria-label="Bookmarks" data-browser-panel="bookmarks" data-browser-overlay="bookmarks" data-browser-overlay-rect="bookmarks"
    onKeyDown={(event) => { if (!inputMethodOwnsKey(event, 'bookmarks_panel', 'browser') && event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); onClose(); } }}>
    <header><strong>BOOKMARKS</strong>
      <input ref={filterRef} type="search" value={filter} onChange={(event) => setFilter(event.target.value)} placeholder="Filter bookmarks" aria-label="Filter bookmarks" />
      <button type="button" aria-label="Close bookmarks" onClick={onClose}>Close</button></header>
    {bookmarks.length === 0 ? <p className="browser-bookmarks__empty">No bookmarks yet. Press {chordText('D')} on a page to save it.</p>
      : shown.length === 0 ? <p className="browser-bookmarks__empty">No bookmark matches “{filter.trim()}”.</p>
        : <ul>{shown.map((b) => <li key={b.id}>
          <button type="button" className="browser-bookmarks__open" disabled={disabled} title={b.url} onClick={() => { onAction('navigate', b.url); onClose(); }}>
            <span className="browser-bookmarks__title">{b.title || b.url}</span><span className="browser-bookmarks__url">{b.url}</span></button>
          <button type="button" aria-label={`Remove bookmark ${b.title || b.url}`} onClick={() => onAction('bookmark_remove', b.url)}>Remove</button>
        </li>)}</ul>}
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{announcement}</span>
  </section>;
}

export default BrowserBookmarks;
