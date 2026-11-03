import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserZoom } from './browserClient';

const SHOW_MS = 1500;

/**
 * The page zoom, shown for as long as it is not 100% so a zoomed page always shows
 * its level and the reset button. Returning to 100% flashes the level briefly and
 * announces it. A 100% receipt already present when the chrome mounts is old news.
 */
export function BrowserZoomBadge({ zoom, onReset }: { readonly zoom: BrowserZoom | null | undefined; readonly onReset: () => void }): ReactElement {
  const seen = useRef(zoom?.receipt_id ?? '');
  const [flash, setFlash] = useState<number | null>(null);
  const receipt = zoom?.receipt_id ?? '';
  const percent = zoom?.percent ?? 100;
  useEffect(() => {
    if (receipt === seen.current) return undefined;
    seen.current = receipt;
    if (percent !== 100) { setFlash(null); return undefined; }
    setFlash(100);
    const timer = setTimeout(() => setFlash(null), SHOW_MS);
    return () => clearTimeout(timer);
  }, [receipt, percent]);
  const shown = percent !== 100 ? percent : flash;
  return <>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{shown === null ? '' : `Page zoom ${shown}%.`}</span>
    {shown !== null && (shown !== 100
      ? <button type="button" className="browser-chrome__zoom-badge" aria-label={`Reset zoom (${shown}%)`} title="Reset zoom (Ctrl+0)" onClick={onReset}>{shown}%</button>
      : <span className="browser-chrome__zoom-badge" aria-hidden="true">{shown}%</span>)}
  </>;
}

export default BrowserZoomBadge;
