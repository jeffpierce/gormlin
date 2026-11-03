import { useCallback, useEffect, useState } from 'react';

export type BrowserPanelName = 'downloads' | 'bookmarks' | 'site_rules';

/**
 * The browser's one open panel (Downloads, Bookmarks, Site permissions). Opening
 * one replaces the others; Escape or a pointer-down outside a [data-browser-panel]
 * element closes it. Each panel keeps its own Close button.
 */
export function useBrowserPanels(): {
  readonly open: BrowserPanelName | null;
  readonly show: (name: BrowserPanelName) => void;
  readonly toggle: (name: BrowserPanelName) => void;
  readonly hide: (name: BrowserPanelName) => void;
} {
  const [open, setOpen] = useState<BrowserPanelName | null>(null);
  const show = useCallback((name: BrowserPanelName) => setOpen(name), []);
  const toggle = useCallback((name: BrowserPanelName) => setOpen((current) => (current === name ? null : name)), []);
  const hide = useCallback((name: BrowserPanelName) => setOpen((current) => (current === name ? null : current)), []);
  useEffect(() => {
    if (open === null) return undefined;
    const onPointerDown = (event: PointerEvent): void => {
      if (event.target instanceof Element && event.target.closest('[data-browser-panel]')) return;
      setOpen(null);
    };
    const onKeyDown = (event: KeyboardEvent): void => { if (event.key === 'Escape') setOpen(null); };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown);
    return () => { document.removeEventListener('pointerdown', onPointerDown, true); document.removeEventListener('keydown', onKeyDown); };
  }, [open]);
  return { open, show, toggle, hide };
}
