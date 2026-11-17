import { useEffect, useRef } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';

type Invoke = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;

/**
 * The browser's own bookkeeping retries itself: a session save, a secure-cookie
 * save or a history read that failed is retried once per failed revision when
 * the pushed browser state shows it, and reported once to the log. Nothing is
 * drawn for it; the person never has to press Retry for the app's own work.
 */
export function useBrowserSelfRetry(state: BrowserViewState, onAction: Invoke): void {
  const tried = useRef(new Set<string>());
  const session = state.session_save;
  const secure = state.secure?.save;
  const history = state.history_status;
  const sessionKey = session && session.state === 'failed' && session.retryable ? `session:${session.latest_revision}` : '';
  const secureKey = secure && secure.state === 'failed' && secure.retryable ? `secure:${secure.generation}` : '';
  const historyFailed = history !== null && history !== undefined && !history.loading
    && (history.read_error === 'history_read_failed' || history.write_error === 'history_write_failed');
  const historyKey = historyFailed ? `history:${history.revision}` : '';
  useEffect(() => {
    const once = (key: string, run: () => void, event: string, cause: string | undefined) => {
      if (key === '' || tried.current.has(key)) return;
      tried.current.add(key);
      reportActiveUIEvent({ level: 'warn', event, surface: 'browser', cause: cause || 'failed',
        fields: { effect: 'retried once by the browser surface', recovery: 'next browser state push' } });
      run();
    };
    once(sessionKey, () => onAction('retry_session_save', undefined, { session_save_revision: session?.latest_revision }),
      'browser.session_save.failed', session?.error_code);
    once(secureKey, () => onAction('retry_secure_cookie_save', undefined, { secure_session_generation: secure?.generation }),
      'browser.secure_save.failed', secure?.error_code);
    once(historyKey, () => onAction('retry_history'), 'browser.history.failed', history?.read_error || history?.write_error);
    // The keys carry the revision; a new failure at a new revision is retried once more.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionKey, secureKey, historyKey]);
}
