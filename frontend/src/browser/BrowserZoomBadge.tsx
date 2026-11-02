import { useEffect, useRef, useState, type ReactElement } from 'react';
import type { BrowserPageZoomPayload } from './browserTabsWire';

const SHOW_MS = 1500;

/**
 * The page zoom after a Ctrl +/-/0 step, shown briefly and announced. A zoom
 * receipt already present when the chrome mounts is old news, not a new step.
 */
export function BrowserZoomBadge({ zoom }: { readonly zoom: BrowserPageZoomPayload | null | undefined }): ReactElement {
  const seen = useRef(zoom?.receipt_id ?? '');
  const [percent, setPercent] = useState<number | null>(null);
  const receipt = zoom?.receipt_id ?? '';
  useEffect(() => {
    if (zoom === null || zoom === undefined || receipt === seen.current) return undefined;
    seen.current = receipt;
    setPercent(zoom.percent);
    const timer = setTimeout(() => setPercent(null), SHOW_MS);
    return () => clearTimeout(timer);
  }, [receipt, zoom]);
  return <>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite">{percent === null ? '' : `Page zoom ${percent}%.`}</span>
    {percent !== null && <span className="browser-chrome__zoom-badge" aria-hidden="true">{percent}%</span>}
  </>;
}

export default BrowserZoomBadge;
