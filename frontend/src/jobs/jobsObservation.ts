export type ObservationState = 'loading' | 'current' | 'stale' | 'unavailable';

export interface ObservationStatus {
  readonly state: ObservationState;
  /** Identity of the last successful result, not the request currently in flight. */
  readonly identity: string | null;
  readonly requestedIdentity: string | null;
  readonly observedAt: number | null;
  readonly cause: string | null;
}

export interface LatestWorkQueue<T> {
  request(work: T): Promise<void>;
  stop(): void;
}

export const emptyObservation = (requestedIdentity: string | null = null): ObservationStatus => ({
  state: 'loading', identity: null, requestedIdentity, observedAt: null, cause: null,
});

export function beginObservation(previous: ObservationStatus, requestedIdentity: string): ObservationStatus {
  return { ...previous, state: 'loading', requestedIdentity };
}

export function currentObservation(identity: string, observedAt = Date.now()): ObservationStatus {
  return { state: 'current', identity, requestedIdentity: identity, observedAt, cause: null };
}

export function failedObservation(previous: ObservationStatus, requestedIdentity: string, cause: string): ObservationStatus {
  return { ...previous, state: previous.observedAt === null ? 'unavailable' : 'stale', requestedIdentity, cause };
}

export function unavailableObservation(previous: ObservationStatus, requestedIdentity: string, cause: string): ObservationStatus {
  return { ...previous, state: 'unavailable', requestedIdentity, cause };
}

export function observationTime(observedAt: number | null): string {
  return observedAt === null ? 'no successful read yet' : new Date(observedAt).toLocaleString();
}

/** The time of day alone, for a status line that sits beside its refresh control. */
function timeOfDay(observedAt: number): string {
  return new Date(observedAt).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}

export function observationMessage(observation: ObservationStatus, subject: string): string {
  const target = observation.requestedIdentity ?? observation.identity ?? 'the selected target';
  const retained = observation.identity === null ? '' : `; showing ${observation.identity}, last observed ${observationTime(observation.observedAt)}`;
  switch (observation.state) {
    case 'loading': return observation.observedAt === null ? `Reading ${subject} for ${target}.` : `Refreshing ${subject} for ${target}${retained}.`;
    case 'current': return observation.observedAt === null ? 'Up to date.' : `Updated ${timeOfDay(observation.observedAt)}.`;
    case 'stale': return `Showing stale ${subject}${retained}. The latest read for ${target} failed: ${observation.cause ?? 'cause unavailable'}`;
    case 'unavailable': return observation.observedAt === null
      ? `No ${subject} observation is available for ${target}. ${observation.cause ?? 'A successful read has not returned.'}`
      : `The latest ${subject} observation for ${target} is unavailable; showing the retained result for ${observation.identity} from ${observationTime(observation.observedAt)}. ${observation.cause ?? ''}`;
  }
  return `No ${subject} observation is available for ${target}.`;
}

/** Serializes refresh work. Requests arriving during a read are coalesced by identity-aware rules, then drained before
 * the shared promise settles. A caller may safely await the actual work requested by a host push or operator action. */
export function createLatestWorkQueue<T>(runWork: (work: T) => Promise<void>, merge: (pending: T, incoming: T) => T,
  onBusy: (busy: boolean) => void): LatestWorkQueue<T> {
  let alive = true;
  let pending: T | null = null;
  let flight: Promise<void> | null = null;

  const run = (): Promise<void> => {
    if (flight !== null) return flight;
    const draining = async (): Promise<void> => {
      while (alive && pending !== null) {
        const next = pending;
        pending = null;
        try { await runWork(next); } catch { /* The owner reports failures and the queue remains available for retry. */ }
      }
    };
    let shared: Promise<void>;
    shared = draining().finally(() => {
      if (flight === shared) flight = null;
      if (!alive) return;
      if (pending !== null) return run();
      onBusy(false);
    });
    flight = shared;
    return shared;
  };

  return {
    request(work) {
      if (!alive) return Promise.resolve();
      pending = pending === null ? work : merge(pending, work);
      onBusy(true);
      return run();
    },
    stop() { alive = false; pending = null; },
  };
}
