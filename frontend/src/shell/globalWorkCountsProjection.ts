import type { HostReady } from '../bridge/client';

export function sameGlobalWorkCounts(a: HostReady['global_work_counts'] | undefined,
  b: HostReady['global_work_counts'] | undefined): boolean {
  if (a === b) return true;
  if (a === undefined || b === undefined) return false;
  const projection = ({ as_of: _asOf, ...value }: NonNullable<HostReady['global_work_counts']>) => value;
  return JSON.stringify(projection(a)) === JSON.stringify(projection(b));
}
