import { useEffect, useState } from 'react';
import { createNowTicker, MINUTE_MS, SECOND_MS, type TickerEnvironment } from './nowTicker';

export { MINUTE_MS, SECOND_MS };

const pageClock: TickerEnvironment = {
  now: () => Date.now(),
  setInterval: (tick, periodMs) => window.setInterval(tick, periodMs),
  clearInterval: (handle) => window.clearInterval(handle as number),
  visible: () => typeof document === 'undefined' || document.visibilityState !== 'hidden',
  onVisibility: (changed) => {
    document.addEventListener('visibilitychange', changed);
    return () => document.removeEventListener('visibilitychange', changed);
  },
};

/** One ticker for the whole page: every row that shows an age or an elapsed time shares its period's one timer. */
const ticker = createNowTicker(pageClock);

/**
 * The current time for text that ages on screen, re-read every periodMs while `live` and the window is visible. Pass the
 * coarsest period the text needs: SECOND_MS for a visible seconds count, MINUTE_MS for "12m". `live` is false while the
 * text is not on screen (a finished run, a hidden surface), so nothing ticks for it.
 */
export function useNow(live: boolean, periodMs: number = SECOND_MS): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!live) return undefined;
    setNow(Date.now());
    return ticker.subscribe(periodMs, setNow);
  }, [live, periodMs]);
  return now;
}
