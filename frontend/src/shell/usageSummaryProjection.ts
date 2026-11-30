import type { UsageSummaryView } from '../usage/usageClient';

/** Host read timestamps describe observation time, not a change to the usage UI. */
export function sameUsageSummaryProjection(a: UsageSummaryView | null, b: UsageSummaryView, showAsOf = false): boolean {
  if (a === null) return false;
  const projection = (value: UsageSummaryView) => {
    const { as_of, live, ...visible } = value;
    const stableLive = live === undefined ? undefined : (({ as_of: liveAsOf, ...rest }) => ({ ...rest, ...(showAsOf ? { as_of: liveAsOf } : {}) }))(live);
    return { ...visible, ...(showAsOf ? { as_of } : {}), live: stableLive };
  };
  return JSON.stringify(projection(a)) === JSON.stringify(projection(b));
}
