import { useCallback, useEffect, useState } from 'react';
import { IdleBackoff, observeReply, scheduleIdle } from '../bridge/idleBackoff';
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
  const [freshnessTick, setFreshnessTick] = useState(0);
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
    if (ready === null) return undefined;
    setCounts(ready.global_work_counts); apply(ready.global_work_counts);
    let disposed = false;
    let inFlight = false; const idle = new IdleBackoff(5000, 15_000);
    const refresh = () => {
      setFreshnessTick((tick) => tick + 1);
      if (inFlight) return;
      inFlight = true;
      void client.globalWorkCounts().then((value) => {
        if (disposed) return;
        observeReply(idle, value); setCounts(value); apply(value);
      }).catch(() => {
        // A failed background read keeps the last observed counts; their observed_at ages them out
        // (globalWorkFreshnessMs) and the bridge already logged the cause.
      }).finally(() => {
        inFlight = false;
      });
    };
    refresh();
    const stop = scheduleIdle(idle, refresh);
    return () => { disposed = true; stop(); };
  }, [apply, client, ready]);
  useEffect(() => {
    if (ready !== null) apply(counts);
  }, [apply, controllers, counts, freshnessTick, ready]);
  return counts;
}
