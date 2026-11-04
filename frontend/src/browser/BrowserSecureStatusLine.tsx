import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserSecureStatus } from './browserClient';
import { LockIcon } from './browserChromeIcons';
import './BrowserSecure.css';

const FALLBACK_REACH = 'Reach: unrestricted (SSO not configured)';
const NOTICE_MS = 8000;
let lastShownNoticeId = '';

/** Lock with a small plus: the secure-tab marker and the new-secure-tab button icon. */
export function SecureTabIcon(): ReactElement { return <svg viewBox="0 0 14 14" aria-hidden="true"><rect x="2" y="6" width="8" height="7" rx="1" /><path d="M4 6V4.5a3 3 0 0 1 6 0V6" /><path d="M12 1v3M10.5 2.5h3" /></svg>; }

/** The "Secure" badge shown before the address input while a secure tab is active. */
export function BrowserSecureBadge(): ReactElement {
  return <span className="browser-chrome__secure-badge" aria-label="Secure tab"><LockIcon />Secure</span>;
}

/** Reach and cookie state for the active secure tab; the host's labels are shown verbatim. */
export function BrowserSecureStatusLine({ secure }: { readonly secure?: BrowserSecureStatus | null }): ReactElement {
  return <div className="browser-chrome__secure-status" role="status" aria-label="Secure tab status">
    <span className="browser-chrome__secure-reach">{secure?.reach_label ?? FALLBACK_REACH}</span>
    {secure?.cookies_label ? <span className="browser-chrome__secure-cookies">{secure.cookies_label}</span> : null}
  </div>;
}

/** The latest secure-tab notice: a new notice id shows its message for a few seconds, once. */
export function BrowserSecureNotice({ secure }: { readonly secure?: BrowserSecureStatus | null }): ReactElement | null {
  const notice = secure?.notice;
  const id = notice?.id ?? '';
  const [shown, setShown] = useState('');
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (id === '' || id === lastShownNoticeId) return;
    lastShownNoticeId = id; setShown(id);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setShown(''), NOTICE_MS);
  }, [id]);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  if (notice === undefined || shown !== notice.id) return null;
  return <div className="browser-chrome__mode-notice browser-chrome__secure-notice" role="status" data-notice-code={notice.code}>{notice.message}</div>;
}
