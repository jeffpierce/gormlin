import type { ReactNode } from 'react';
import '../primitives/focus';
import '../primitives/target-size/target-size.css';
import './TopBar.css';

export interface TopBarProps {
  readonly conversationCount?: number;
  readonly liveCluster?: ReactNode;
  /** The saved-conversation picker owns its catalog and resume actions. */
  readonly conversationPicker?: ReactNode;
  readonly onSelectSession?: () => void;
  readonly onSearch?: () => void;
  /** Opens the in-app manual (also F1 and the macOS Help menu). */
  readonly onHelp?: () => void;
  /** The Goals trigger (it owns its own panel); sits left of search and Help on every page. */
  readonly goals?: ReactNode;
}

export function TopBar({ conversationCount, liveCluster, conversationPicker, onSelectSession, onSearch, onHelp, goals }: TopBarProps) {
  return (
    <header className="gormlinTopBar" data-focus-zone="topbar" data-testid="top-bar" aria-label="Workspace controls">
      {conversationPicker ?? (
        <button type="button" className="gormlinTopBar__sessionPicker target-size" data-session-picker="" onClick={onSelectSession}
          aria-label={conversationCount === undefined ? 'All conversations' : `All conversations, ${conversationCount}`}>
          <svg className="gormlinTopBar__icon" width="14" height="14" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true" focusable="false"><path d="M2.6 4.6h12.8M2.6 9h12.8M2.6 13.4h7" /></svg>
          <span>All conversations</span>
          {conversationCount !== undefined ? <span className="gormlinTopBar__sessionCount">{conversationCount}</span> : null}
        </button>
      )}
      {liveCluster !== undefined ? <div className="gormlinTopBar__liveCluster">{liveCluster}</div> : null}
      {goals !== undefined ? <div className="gormlinTopBar__goals">{goals}</div> : null}
      <button type="button" className="gormlinTopBar__search target-size" onClick={onSearch} disabled={onSearch === undefined} aria-label="Search conversation titles" aria-keyshortcuts="Control+K" title="Search conversation titles (Ctrl K)">
        <svg className="gormlinTopBar__icon" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true" focusable="false"><circle cx="7" cy="7" r="4.4" /><path d="M10.4 10.4L14 14" /></svg>
        <span className="gormlinTopBar__searchKey">Ctrl K</span>
      </button>
      {onHelp !== undefined ? (
        <button type="button" className="gormlinTopBar__help target-size" onClick={onHelp} aria-label="Help" aria-keyshortcuts="F1" title="Help (F1)">
          <svg className="gormlinTopBar__icon" width="14" height="14" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true" focusable="false"><circle cx="10" cy="10" r="7.7" /><path d="M7.7 7.9c0-1.4 1-2.3 2.4-2.3s2.3.9 2.3 2.1c0 1.7-2.3 1.8-2.3 3.4M10.1 14.1v.2" /></svg>
          <span className="gormlinTopBar__helpLabel">Help</span>
        </button>
      ) : null}
    </header>
  );
}

export default TopBar;
