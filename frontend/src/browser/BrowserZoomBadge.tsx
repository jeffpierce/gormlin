import { useEffect, useRef, useState, type ReactElement } from 'react';
import { chordText } from './browserChord';

const SHOW_MS = 1500;

/**
 * The active tab's page zoom, shown for as long as it is not 100% so a zoomed page
 * always shows its level and the reset button. When the same tab returns to 100%
 * the level flashes briefly and is announced. Switching tabs never flashes.
 */
export function BrowserZoomBadge({ tabId, percent, onReset }: {
  readonly tabId: string; readonly percent: number; readonly onReset: () => void;
}): ReactElement {
  const last = useRef({ tabId, percent });
  const [flash, setFlash] = useState(false);
  useEffect(() => {
    const before = last.current;
    last.current = { tabId, percent };
    if (before.tabId !== tabId || before.percent === 100 || percent !== 100) { setFlash(false); return undefined; }
    setFlash(true);
    const timer = setTimeout(() => setFlash(false), SHOW_MS);
    return () => clearTimeout(timer);
  }, [tabId, percent]);
  const shown = percent !== 100 ? percent : flash ? 100 : null;
  return <>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{shown === null ? '' : `Page zoom ${shown}%.`}</span>
    {shown !== null && (shown !== 100
      ? <button type="button" className="browser-chrome__zoom-badge" aria-label={`Reset zoom (${shown}%)`} title={`Reset zoom (${chordText('0')})`} onClick={onReset}>{shown}%</button>
      : <span className="browser-chrome__zoom-badge" aria-hidden="true">{shown}%</span>)}
  </>;
}

export default BrowserZoomBadge;
