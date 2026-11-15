import { useState, type ReactElement } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * A tab's icon: the spinner while loading, else the page's own icon, else the
 * globe. The browser fetches the icon and sends a shell-local image reference; the shell
 * never requests a page-chosen address. An image that fails to decode is
 * recorded and the globe stays for it.
 */
export function TabIcon({ loading, faviconURL }: { readonly loading: boolean; readonly faviconURL?: string }): ReactElement {
  const [failed, setFailed] = useState('');
  if (loading) return <span className="browser-chrome__spinner" aria-hidden="true" />;
  if (faviconURL !== undefined && faviconURL !== failed) {
    return <img className="browser-chrome__favicon" src={faviconURL} alt="" aria-hidden="true" decoding="async"
      onError={() => { setFailed(faviconURL); reportActiveUIEvent({ level: 'warn', event: 'browser.favicon.load_failed', surface: 'browser', fields: { bytes: faviconURL.length } }); }} />;
  }
  return <svg className="browser-chrome__globe" viewBox="0 0 14 14" aria-hidden="true"><circle cx="7" cy="7" r="5.5" /><path d="M1.8 7h10.4M7 1.5c1.6 1.5 1.6 9.5 0 11M7 1.5c-1.6 1.6-1.6 9.5 0 11" /></svg>;
}

export default TabIcon;
