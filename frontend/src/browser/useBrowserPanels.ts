import { useCallback, useEffect, useMemo, useState } from 'react';
import { createTransport, type FlatEnvelope } from '../bridge/transport';
import { SchemaBrowserPageActivated } from '../bridge/generated/browser.gen';
import { inputMethodOwnsKey } from '../primitives/keyboard/inputMethodKey';

export type BrowserPanelName = 'downloads' | 'bookmarks' | 'site_rules' | 'site_tools';

/**
 * The browser's one open panel (Downloads, Bookmarks, Site permissions, Site tools). Opening
 * one replaces the others; Escape, a pointer-down outside a [data-browser-panel]
 * element, or the host's page-activated event (a click in, or focus moved to,
 * the web page, which is its own native window the shell never sees) closes it.
 * Each panel keeps its own Close button.
 */
export function useBrowserPanels(): {
  readonly open: BrowserPanelName | null;
  readonly show: (name: BrowserPanelName) => void;
  readonly toggle: (name: BrowserPanelName) => void;
  readonly hide: (name: BrowserPanelName) => void;
} {
  const transport = useMemo(() => createTransport(), []);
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
    // Esc that cancels an input method's composition (in the Bookmarks filter or any field) closes no panel.
    const onKeyDown = (event: KeyboardEvent): void => { if (!inputMethodOwnsKey(event, 'browser_panels', 'browser') && event.key === 'Escape') setOpen(null); };
    const onHost = (env: FlatEnvelope): void => {
      if (env.kind === 'event' && env.schema_version === SchemaBrowserPageActivated) setOpen(null);
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown);
    const unsubscribe = transport.subscribe(onHost);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown);
      unsubscribe();
    };
  }, [open, transport]);
  return { open, show, toggle, hide };
}
