import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGHoldSnapshot } from '../bridge/dagWire';
import type { HoldTarget } from './useControlPlane';

export interface RulingBannerState {
  readonly observedHolds: readonly DAGHoldSnapshot[];
  readonly asOf: string | null;
  readonly holds: readonly DAGHoldSnapshot[];
  readonly count: number;
  readonly observed: boolean;
  readonly pageBound: boolean;
  readonly loading: boolean;
  readonly stale: boolean;
  readonly error: string | null;
  readonly onRule: () => void;
}

const readableError = (cause: unknown): string => {
  if (cause instanceof Error && cause.message) return cause.message;
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string') return cause.message;
  return 'The hold observation is unavailable. Refresh to check saved state.';
};

const targetOf = (hold: DAGHoldSnapshot): HoldTarget => ({
  runId: hold.run_id, taskId: hold.task_id, attemptId: hold.attempt_id,
  holdId: hold.hold_id, generation: hold.generation, nonce: crypto.randomUUID(),
});

export function useRulingBanner(client: HostClient, ready: boolean, onNavigate: (target: HoldTarget) => void): RulingBannerState {
  const [holds, setHolds] = useState<readonly DAGHoldSnapshot[]>([]);
  const [observedHolds, setObservedHolds] = useState<readonly DAGHoldSnapshot[]>([]);
  const [asOf, setAsOf] = useState<string | null>(null);
  const [observed, setObserved] = useState(false);
  const [pageBound, setPageBound] = useState(false);
  const [loading, setLoading] = useState(false);
  const [stale, setStale] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const mounted = useRef(false);
  const inFlight = useRef(false);
  const pollGeneration = useRef(0);
  const observedClient = useRef<HostClient | null>(null);
  const poll = useCallback(async () => {
    if (!ready || !mounted.current || inFlight.current) return;
    inFlight.current = true;
    const generation = ++pollGeneration.current;
    setLoading(true);
    try {
      const snapshot = await client.queryDAG({ limit: 1, hold_limit: 100 });
      if (!mounted.current || pollGeneration.current !== generation) return;
      const actionable = snapshot.holds.filter((hold) => hold.state === 'open' && (hold.can_reply || hold.can_approve));
      observedClient.current = client;
      setObservedHolds(snapshot.holds); setAsOf(snapshot.generated_at);
      setHolds(actionable); setPageBound(snapshot.holds_has_more); setObserved(true); setStale(false); setError(null);
    } catch (cause) {
      if (mounted.current && pollGeneration.current === generation) { setStale(true); setError(readableError(cause)); }
    } finally {
      inFlight.current = false;
      if (mounted.current && pollGeneration.current === generation) setLoading(false);
    }
  }, [client, ready]);
  useEffect(() => {
    mounted.current = true;
    setStale(true); setLoading(ready); setError(ready ? null : 'The host observation is unavailable. Refresh to check saved state.');
    if (ready) void poll();
    const timer = window.setInterval(() => { void poll(); }, 2000);
    return () => { mounted.current = false; pollGeneration.current += 1; window.clearInterval(timer); };
  }, [poll, ready]);
  const onRule = useCallback(() => {
    const hold = holds[0];
    if (!ready || stale || observedClient.current !== client || hold === undefined) return;
    onNavigate(targetOf(hold));
  }, [client, holds, onNavigate, ready, stale]);
  const sameClient = observedClient.current === client;
  return { holds, observedHolds: sameClient ? observedHolds : [], asOf: sameClient ? asOf : null,
    count: holds.length, observed: observed && sameClient, pageBound, loading, stale: stale || !ready || !sameClient, error, onRule };
}
