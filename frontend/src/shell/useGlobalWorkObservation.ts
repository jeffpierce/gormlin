import { useCallback, useEffect, useRef, useState } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient, HostReady } from '../bridge/client';
import { withLiveOperations, type ConversationController } from './conversationControllerState';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';

/** Joins the host's qualified current-work snapshot to retained controllers.
 * Empty/error snapshots invalidate live affordances; durable dispatch rows do
 * not promote themselves back into active work. */
export function useGlobalWorkObservation(client: HostClient, ready: HostReady | null,
  controllers: Readonly<Record<string, ConversationController>>,
  write: (update: (items: Record<string, ConversationController>) => Record<string, ConversationController>) => void) {
  const [counts, setCounts] = useState<HostReady['global_work_counts']>();
  const [error, setError] = useState<string | null>(null);
  const readRef = useRef<() => Promise<void>>(async () => undefined);
  const retry = useCallback(() => readRef.current(), []);
  // The host retains qualified operations while reporting unavailable readers.
  const partial = (value: HostReady['global_work_counts'] | undefined) =>
    ((value as (HostReady['global_work_counts'] & { issues?: readonly unknown[] }) | undefined)?.issues?.length ?? 0) > 0
    || (value?.unobserved ?? 0) > 0;
  const apply = useCallback((value: HostReady['global_work_counts'] | undefined) => {
    const observations = (value?.operations ?? []) as readonly ActiveWorkItem[];
    write((items) => {
      let changed = false;
      const next = Object.fromEntries(Object.entries(items).map(([id, item]) => {
        const live = withLiveOperations(item, observations, value?.as_of, value?.scope, value?.completeness);
        changed ||= live !== item; return [id, live];
      }));
      return changed ? next : items;
    });
  }, [write]);
  useEffect(() => {
    if (ready === null) { setCounts(undefined); apply(undefined); setError(null); return undefined; }
    setCounts(ready.global_work_counts); apply(ready.global_work_counts);
    setError(partial(ready.global_work_counts) ? 'Some live work could not be observed. Retry to refresh.' : null);
    let disposed = false, failed = false, again = false;
    let pending: Promise<void> | null = null;
    // Pushes and explicit retry share one reader. Demand arriving during a read
    // gets one trailing fresh snapshot; attaching to the older read is not enough.
    // Retired-session responses cannot restore authority in the new session.
    const read = (): Promise<void> => {
      if (pending !== null) { again = true; return pending; }
      pending = (async () => {
        do {
          again = false;
          try {
            const value = await client.globalWorkCounts();
            if (disposed) return;
            if (value.scope !== 'host-active-work' || value.completeness !== 'active-only'
              || !Number.isFinite(Date.parse(value.as_of))) throw new Error('Unqualified global-work snapshot');
            setCounts(value); apply(value);
            setError(partial(value) ? 'Some live work could not be observed. Retry to refresh.' : null);
            if (failed) reportActiveUIEvent({ level: 'info', event: 'global_work.read.recovered', surface: 'shell' });
            failed = false;
          } catch (cause) {
            if (disposed) return;
            setCounts(undefined); apply(undefined);
            setError('Live work status unavailable. Retry to refresh.');
            if (!failed) reportActiveUIEvent({ level: 'warn', event: 'global_work.read.failed', surface: 'shell',
              cause: cause instanceof Error ? cause.message : String(cause),
              fields: { effect: 'live authority invalidated', recovery: 'next push or operator retry' } });
            failed = true;
          }
        } while (again && !disposed);
      })().finally(() => { pending = null; });
      return pending;
    };
    readRef.current = read;
    const stop = subscribePushedRead(client, 'global_work', read, { minGapMs: 1000 });
    return () => { disposed = true; stop(); readRef.current = async () => undefined; };
  }, [apply, client, ready]);
  useEffect(() => {
    if (ready !== null) apply(counts);
  }, [apply, controllers, counts, ready]);
  return { counts: partial(counts) ? undefined : counts, error, retry };
}
