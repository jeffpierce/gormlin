import type { ReactElement } from 'react';
import type { BrowserViewState } from './browserControl';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import { BrowserSecureNotice, BrowserSecureStatusLine } from './BrowserSecureStatusLine';
import './BrowserPersistenceStatus.css';

export function BrowserPersistenceStatus({ state, activeSecure, busyActions, onAction }: {
  readonly state: BrowserViewState;
  readonly activeSecure: boolean;
  readonly busyActions: ReadonlySet<BrowserControlAction>;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}): ReactElement {
  const session = state.session_save;
  const secure = state.secure?.save;
  const sessionVisible = session !== undefined && session !== null && !['idle', 'saved'].includes(session.state);
  const secureVisible = secure !== undefined && secure !== null && ['pending', 'saving', 'failed'].includes(secure.state);
  const sessionBusy = busyActions.has('retry_session_save');
  const secureBusy = busyActions.has('retry_secure_cookie_save');
  return <>
    {activeSecure && <BrowserSecureStatusLine secure={state.secure} />}
    {sessionVisible && <div className="browser-persistence" data-state={session.state}>
      <span role="status" aria-label="Browser session save status">{session.message || (session.state === 'saving' || session.state === 'pending'
        ? 'Browser session changes are waiting to be saved.' : 'Browser session changes have not been saved. A restart may restore the older session.')}</span>
      {session.retryable && <button type="button" disabled={sessionBusy}
        onClick={() => onAction('retry_session_save', undefined, { session_save_revision: session.latest_revision })}>
        {sessionBusy ? 'Retrying session save…' : 'Retry session save'}
      </button>}
    </div>}
    {secureVisible && <div className="browser-persistence" data-state={secure.state}>
      <span role="status" aria-label="Secure cookie save status">{secure.message || (secure.state === 'failed'
        ? 'The latest secure cookies were not saved. The previous sealed jar is unchanged.' : 'Saving a secure cookie snapshot.')}</span>
      {secure.retryable && <button type="button" disabled={secureBusy}
        onClick={() => onAction('retry_secure_cookie_save', undefined, { secure_session_generation: secure.generation })}>
        {secureBusy ? 'Retrying secure save…' : 'Retry secure cookie save'}
      </button>}
    </div>}
    <BrowserSecureNotice secure={state.secure} />
  </>;
}
