import { useEffect, useRef, useState } from 'react';
import '../primitives/target-size/target-size.css';
import './TranscriptLocalNotice.css';

/** Keep the recovery button mounted while it owns focus, even after recovery. */
export function ModelChoiceRefreshNotice({ unverified, refresh }: {
  readonly unverified: boolean;
  readonly refresh: () => Promise<void>;
}) {
  const [focused, setFocused] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const active = useRef(false);
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  if (!unverified && !focused && !busy) return null;
  const retry = () => {
    if (active.current) return;
    active.current = true; setBusy(true); setFailed(false);
    void refresh().catch(() => { if (mounted.current) setFailed(true); }).finally(() => {
      active.current = false;
      if (mounted.current) setBusy(false);
    });
  };
  const message = failed ? 'The saved model choice could not be refreshed. Try again.'
    : unverified ? 'The displayed model choice is unverified. Refresh saved state before sending.'
      : 'The saved model choice was refreshed.';
  return <div className={`transcriptLocalNotice transcriptLocalNotice--${unverified || failed ? 'error' : 'success'}`}
    role={unverified || failed ? 'alert' : 'status'} onFocus={() => setFocused(true)}
    onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false); }}>
    <span>{message}</span>
    <button type="button" className="target-size" aria-disabled={busy} onClick={retry}>
      {busy ? 'Refreshing saved state…' : 'Refresh saved state'}
    </button>
  </div>;
}
