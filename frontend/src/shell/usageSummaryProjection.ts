import type { UsageSummaryView } from '../usage/usageClient';

/** Host read timestamps describe observation time, not a change to the usage UI. */
export function sameUsageSummaryProjection(a: UsageSummaryView | null, b: UsageSummaryView): boolean {
  if (a === null) return false;
  const projection = (value: UsageSummaryView) => {
    const { as_of: _asOf, live, ...visible } = value;
    const stableLive = live === undefined ? undefined : (({ as_of: _liveAsOf, ...rest }) => rest)(live);
    return { ...visible, live: stableLive };
  };
  return JSON.stringify(projection(a)) === JSON.stringify(projection(b));
}
