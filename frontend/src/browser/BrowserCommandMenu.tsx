import { useEffect, useRef, useState, type ReactElement } from 'react';
import { usePageActivated } from './useBrowserPanels';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import { takeWheelAvailable } from './browserOwnerActions';
import { chordAria } from './browserChord';

export interface BrowserCommandMenuProps {
  readonly state: Pick<BrowserViewState, 'active_tab_id' | 'tabs' | 'input_owner' | 'attached'>;
  readonly nativeLoading: boolean;
  readonly onSitePermissions: () => void;
  readonly onBookmarks: () => void;
  readonly onNavigate: (action: BrowserControlAction) => void;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function MenuIcon(): ReactElement {
  return <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 4h10M3 8h10M3 12h10" /></svg>;
}

export function BrowserCommandMenu({ state, nativeLoading, onSitePermissions, onBookmarks, onNavigate, onAction }: BrowserCommandMenuProps): ReactElement {
  const [open, setOpen] = useState(false);
  const menuRef = useRef<HTMLDetailsElement>(null);
  const summaryRef = useRef<HTMLElement>(null);
  const close = (restoreFocus: boolean): void => {
    setOpen(false);
    if (restoreFocus) requestAnimationFrame(() => summaryRef.current?.focus());
  };
  useEffect(() => {
    if (!open) return undefined;
    const closeOutside = (event: PointerEvent): void => {
      if (event.target instanceof Node && !menuRef.current?.contains(event.target)) close(false);
    };
    document.addEventListener('pointerdown', closeOutside);
    return () => document.removeEventListener('pointerdown', closeOutside);
  }, [open]);
  // The page is its own native window: a click in it, or a tab change, closes the menu.
  usePageActivated(() => { if (open) close(false); });
  useEffect(() => { setOpen(false); }, [state.active_tab_id]);
  const run = (action: BrowserControlAction, options?: BrowserControlOptions): void => {
    if (action === 'take_wheel' || action === 'stop_agent' || options !== undefined) onAction(action, undefined, options);
    else onNavigate(action);
    close(true);
  };
  const activeTab = state.tabs.find((tab) => tab.id === state.active_tab_id);
  const canTakeWheel = takeWheelAvailable(state);
  return <details ref={menuRef} className="browser-chrome__menu" data-browser-overlay="menu" open={open}
    onToggle={(event) => {
      const isOpen = event.currentTarget.open;
      setOpen(isOpen);
      if (isOpen) summaryRef.current?.focus();
    }}
    onKeyDown={(event) => {
      if (event.key !== 'Escape') return;
      event.preventDefault(); event.stopPropagation(); close(true);
    }}>
    <summary ref={summaryRef} className="target-size" aria-label="Browser menu"><MenuIcon /></summary>
    <div className="browser-chrome__menu-panel" data-browser-overlay-rect="menu">
      <strong>COMMAND</strong>
      <button type="button" className="target-size" disabled={!canTakeWheel} title={canTakeWheel ? undefined : 'No agent is driving this browser'} onClick={() => run('take_wheel')}>Take the wheel</button>
      <button type="button" className="target-size" disabled={state.input_owner.state !== 'agent'} title={state.input_owner.state === 'agent' ? undefined : 'No agent is driving this browser'} onClick={() => run('stop_agent')}>Stop agent</button>
      <button type="button" onClick={() => run('reopen_closed_tab')}>Reopen closed tab</button>
      <button type="button" disabled={state.active_tab_id === ''} onClick={() => run('set_tab_pinned', { tab_id: activeTab?.id ?? '', pinned: !(activeTab?.pinned ?? false) })}>
        {activeTab?.pinned ? 'Unpin this tab' : 'Pin this tab'}
      </button>
      <button type="button" aria-keyshortcuts={chordAria('Shift+O')} onClick={() => { onBookmarks(); close(false); }}>Bookmarks</button>
      <button type="button" onClick={() => { onSitePermissions(); close(true); }}>Site permissions</button>
      <button type="button" disabled={!nativeLoading} onClick={() => run('stop')}>Stop loading</button>
    </div>
  </details>;
}

export default BrowserCommandMenu;
