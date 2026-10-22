import { useCallback } from 'react';

/**
 * README.md:365 / Gormlin A11y Pass.dc.html:434 -- Ctrl+6 is "Stage ->
 * Browser, land on the chatbar", not the generic [data-stage-tabs] stage-
 * zone entry every other Ctrl+<tab> shortcut uses (useFocusZones.ts). The
 * chatbar input itself is owned by the Browser surface
 * (frontend/src/browser/BrowserChrome.tsx); this queries its rendered DOM
 * by ARIA role rather than reaching into that surface's internals.
 */
export function useBrowserChatbarFocus(openBrowserStage: () => void): () => void {
  return useCallback(() => {
    openBrowserStage();
    requestAnimationFrame(() => {
      document.querySelector<HTMLElement>('[data-focus-zone="stage"] .browser-chrome__chatbar input[role="combobox"]')?.focus();
    });
  }, [openBrowserStage]);
}
