import type { ReactElement } from 'react';
import type { BrowserControlApi } from './browserControl';
import './BrowserCloseStatus.css';

export function BrowserCloseStatus({ state, pending, onRetry }: {
  readonly state: BrowserControlApi['state']['close'];
  readonly pending: boolean;
  readonly onRetry: () => void;
}): ReactElement | null {
  if (state === null || state === undefined) return null;
  return <section className="browser-close-status" aria-label="Application close status">
    <span role="status" aria-live="polite">{state.message || 'Closing is still in progress. The application is keeping its resources available.'}</span>
    {state.retryable && <button type="button" onClick={onRetry} disabled={pending}>
      {pending ? 'Retry requested…' : 'Retry closing'}
    </button>}
  </section>;
}