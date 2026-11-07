import { useEffect, useRef } from 'react';
import type { BrowserControlApi } from '../browser/browserControl';

/** A link the OS handed Gormlin (it is the default browser) opens as a new Browser tab; this shows the Browser stage when the host reports another one. */
export function useExternalOpenReveal(browser: BrowserControlApi, openStage: (tab: 'browser') => void): void {
  const seen = useRef(0);
  const seq = browser.state.external_open_seq ?? 0;
  useEffect(() => {
    if (seq > seen.current) { seen.current = seq; openStage('browser'); }
  }, [seq, openStage]);
}
