import { useState, type ReactElement } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

function hostOf(url: string): string {
  try { return new URL(url).host; } catch { return 'unparseable'; }
}

/**
 * A tab's icon: the spinner while loading, else the page's own icon, else the
 * globe. The host sends only http(s) icon addresses. An icon that fails to
 * load is recorded (host only) and the globe stays for that address.
 */
export function TabIcon({ loading, faviconURL }: { readonly loading: boolean; readonly faviconURL?: string }): ReactElement {
  const [failed, setFailed] = useState('');
  if (loading) return <span className="browser-chrome__spinner" aria-hidden="true" />;
  if (faviconURL !== undefined && faviconURL !== failed) {
    return <img className="browser-chrome__favicon" src={faviconURL} alt="" aria-hidden="true" referrerPolicy="no-referrer" decoding="async"
      onError={() => { setFailed(faviconURL); recordDiagnosticMetadata('browser.favicon.load_failed', { host: hostOf(faviconURL) }, 'warn'); }} />;
  }
  return <svg className="browser-chrome__globe" viewBox="0 0 14 14" aria-hidden="true"><circle cx="7" cy="7" r="5.5" /><path d="M1.8 7h10.4M7 1.5c1.6 1.5 1.6 9.5 0 11M7 1.5c-1.6 1.6-1.6 9.5 0 11" /></svg>;
}

export default TabIcon;
