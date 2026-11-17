import { useCallback, useLayoutEffect, useRef } from 'react';
import type { useBrowserControl } from '../browser/browserControl';

/**
 * Transcript links use the same observed target and ownership as Browser controls.
 * A file: URL reaches here only from the host, which checked the file and built it.
 */
export function useTranscriptLinks({ browser, openBrowser, selectPage, reportError, announce }: {
  browser: ReturnType<typeof useBrowserControl>;
  openBrowser: () => void;
  selectPage: () => void;
  reportError: (message: string | null) => void;
  announce: (priority: 'polite' | 'assertive', message: string) => void;
}): (url: string) => void {
  const latest = useRef({ browser, openBrowser, selectPage, reportError, announce });
  useLayoutEffect(() => { latest.current = { browser, openBrowser, selectPage, reportError, announce }; });
  return useCallback((url: string) => {
    const { browser, openBrowser, selectPage, reportError, announce } = latest.current;
    const fail = (message: string): void => { reportError(message); announce('assertive', message); };
    if (!/^(https?:\/\/|file:\/\/\/)/i.test(url)) { fail('This link needs an absolute HTTP or HTTPS address.'); return; }
    if (!browser.state.attached || !browser.state.target_id || browser.state.generation === null) {
      fail('Browser is not attached yet. Try the link again when Browser is available.'); return;
    }
    if (browser.state.input_owner.state !== 'human') {
      fail('Browser input is unavailable until human ownership is observed. Open Browser to review its current owner.'); return;
    }
    reportError(null); selectPage(); openBrowser();
    announce('polite', 'Opening link in a new Browser tab.');
    void browser.control('new_tab', url).then((reply) => {
      if (reply.outcome === 'rejected' || reply.error) fail(reply.error ?? reply.error_code ?? 'Browser could not open this link.');
    }).catch((error: unknown) => fail(error instanceof Error ? error.message : 'Browser could not open this link.'));
  }, []);
}
