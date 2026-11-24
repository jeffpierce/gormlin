import { useEffect, useRef, type ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import './BrowserPanels.css';

export interface BrowserTabMenuProps {
  readonly anchor: { readonly x: number; readonly y: number };
  readonly tab: { readonly id: string; readonly pinned: boolean };
  readonly openTabs: number;
  readonly disabled: boolean;
  readonly navigationDisabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly onClose: () => void;
}

const MENU_WIDTH = 210;

/** Right-click menu for one browser tab: pin, new tab, close, close others. */
export function BrowserTabMenu({ anchor, tab, openTabs, disabled, navigationDisabled, onAction, onClose }: BrowserTabMenuProps): ReactElement {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus();
    const outside = (event: PointerEvent): void => { if (event.target instanceof Node && !ref.current?.contains(event.target)) onClose(); };
    document.addEventListener('pointerdown', outside);
    return () => document.removeEventListener('pointerdown', outside);
  }, [onClose]);
  const run = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions): void => { onAction(action, url, options); onClose(); };
  const left = Math.max(4, Math.min(anchor.x, window.innerWidth - MENU_WIDTH - 4));
  return <div ref={ref} className="browser-tab-menu" role="menu" aria-label="Tab actions" data-browser-overlay="tab-menu" data-browser-overlay-rect="tab-menu"
    style={{ left, top: anchor.y }}
    onKeyDown={(event) => {
      if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); onClose(); return; }
      if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
      event.preventDefault();
      const items = Array.from(ref.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []);
      const at = items.indexOf(document.activeElement as HTMLButtonElement);
      items[(at + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus();
    }}>
    <button type="button" role="menuitem" disabled={disabled} onClick={() => run('set_tab_pinned', undefined, { tab_id: tab.id, pinned: !tab.pinned })}>{tab.pinned ? 'Unpin tab' : 'Pin tab'}</button>
    <button type="button" role="menuitem" disabled={navigationDisabled} onClick={() => run('new_tab', 'about:blank')}>New tab</button>
    <button type="button" role="menuitem" disabled={navigationDisabled} onClick={() => run('new_secure_tab', 'about:blank')}>New secure tab</button>
    <button type="button" role="menuitem" disabled={disabled || tab.pinned} title={tab.pinned ? 'Unpin this tab before closing it' : undefined} onClick={() => run('close_tab', undefined, { tab_id: tab.id })}>Close tab</button>
    <button type="button" role="menuitem" disabled={disabled || openTabs < 2} title="Pinned tabs stay open" onClick={() => run('close_other_tabs', undefined, { tab_id: tab.id })}>Close other tabs</button>
  </div>;
}

export default BrowserTabMenu;
