import { useEffect, useRef, useState, type ReactElement } from 'react';
import { pageHostClient } from '../bridge/client';
import { defaultBrowserOutcome, useDefaultBrowser } from './useDefaultBrowser';

/** The one-time offer on the Browser stage. It records that it was shown the first time it appears, so a later launch never offers again; Make default and Not now both close it. Never a nag. */
export function DefaultBrowserOffer(): ReactElement | null {
  const { state, error, busy, act } = useDefaultBrowser(pageHostClient());
  const [open, setOpen] = useState(false);
  const [closed, setClosed] = useState(false);
  const recorded = useRef(false);
  useEffect(() => {
    if (state === null || recorded.current || closed) return;
    if (state.offer_pending && state.supported && state.registered && !state.is_default) {
      recorded.current = true;
      setOpen(true);
      void act('offer_shown');
    }
  }, [state, closed, act]);
  if (!open || closed || state === null || state.is_default) return null;
  const outcome = defaultBrowserOutcome(state);
  return <section className="browser-surface__offer" aria-label="Default browser offer">
    <span className="browser-surface__offer-copy">
      <strong>Make Gormlin your default browser?</strong>
      <span>{outcome || 'Links you click in other apps will open here, in a new tab. You can change this any time in Admin.'}</span>
      {error !== '' && <span role="alert">{error}</span>}
    </span>
    <span className="browser-surface__owner-actions">
      <button type="button" className="browser-surface__owner-button browser-surface__owner-button--primary" disabled={busy} onClick={() => void act('make_default')}>Make default</button>
      <button type="button" className="browser-surface__owner-button" disabled={busy} onClick={() => { setClosed(true); void act('offer_dismiss'); }}>Not now</button>
    </span>
  </section>;
}
