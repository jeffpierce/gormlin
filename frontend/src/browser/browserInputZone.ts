import { useEffect, useRef, type MutableRefObject } from 'react';
import { pageHostClient } from '../bridge/client';
import { SchemaBrowserPageActivated } from '../bridge/generated/browser.gen';

/** Where the operator's last input went: the browser surface, another part of the shell, or outside this document. */
export type InputZone = 'browser' | 'shell' | 'elsewhere';

const BROWSER_SURFACE = '.browser-surface, .stage__panel--browser';

/**
 * Tracks the zone of the operator's last input while the Browser stage is mounted.
 * A pointer-down or key in the shell names its zone; a key on the document body
 * changes nothing (a click on blank chrome leaves focus there). The web page is
 * its own native window, so a click in it reaches the shell only as the host's
 * page-activated event or as this window losing focus; both read as elsewhere.
 */
export function useLastInputZone(): MutableRefObject<InputZone> {
  const zone = useRef<InputZone>('elsewhere');
  useEffect(() => {
    const onInput = (event: Event): void => {
      const target = event.target;
      if (!(target instanceof Element) || target === document.body || target === document.documentElement) return;
      zone.current = target.closest(BROWSER_SURFACE) !== null ? 'browser' : 'shell';
    };
    const onElsewhere = (): void => { zone.current = 'elsewhere'; };
    document.addEventListener('pointerdown', onInput, true);
    document.addEventListener('keydown', onInput, true);
    window.addEventListener('blur', onElsewhere);
    const stopEvents = pageHostClient().subscribeEvents((event) => {
      if (event.schema_version === SchemaBrowserPageActivated) onElsewhere();
    });
    return () => {
      document.removeEventListener('pointerdown', onInput, true);
      document.removeEventListener('keydown', onInput, true);
      window.removeEventListener('blur', onElsewhere);
      stopEvents();
    };
  }, []);
  return zone;
}
