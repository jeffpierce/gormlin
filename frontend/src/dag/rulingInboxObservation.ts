import type { DAGHoldSnapshot } from '../bridge/dagWire';

export interface GlobalRulingObservation {
  readonly observedHolds: readonly DAGHoldSnapshot[];
  readonly count: number;
  readonly observed: boolean;
  readonly pageBound: boolean;
  readonly loading: boolean;
  readonly stale: boolean;
  readonly error: string | null;
}

export function isCompleteGlobalRulingEmpty(observation: GlobalRulingObservation): boolean {
  return observation.observed && !observation.loading && !observation.stale && !observation.error
    && !observation.pageBound && observation.count === 0 && observation.observedHolds.length === 0;
}
