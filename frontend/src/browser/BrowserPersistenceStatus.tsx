import type { ReactElement } from 'react';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { BrowserSecureNotice, BrowserSecureStatusLine } from './BrowserSecureStatusLine';
import { useBrowserSelfRetry } from './useBrowserSelfRetry';
import './BrowserPersistenceStatus.css';

/* Session and secure-cookie saves are the browser's own bookkeeping: they are
 * not drawn, and a failed one is retried by useBrowserSelfRetry. The secure
 * tab's reach and cookie labels and its one-time notice stay. */
export function BrowserPersistenceStatus({ state, activeSecure, onAction }: {
  readonly state: BrowserViewState;
  readonly activeSecure: boolean;
  readonly busyActions?: ReadonlySet<BrowserControlAction>;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}): ReactElement {
  useBrowserSelfRetry(state, onAction);
  return <>
    {activeSecure && <BrowserSecureStatusLine secure={state.secure} />}
    <BrowserSecureNotice secure={state.secure} />
  </>;
}
