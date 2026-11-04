import { useCallback, useEffect, useState } from 'react';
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
    // The count is read once and again whenever the host reports that work moved. Between pushes it is current by
    // construction, so the observation is stamped with the time it was received rather than aging out on a timer.
    const stop = subscribePushedRead(client, 'global_work', async () => {
      const value = await client.globalWorkCounts();
      if (disposed) return;
      setCounts(value); apply(value);
    }, { minGapMs: 1000 });
    return () => { disposed = true; stop(); };
  }, [apply, client, ready]);
  useEffect(() => {
    if (ready !== null) apply(counts);
  }, [apply, controllers, counts, ready]);
  return counts;
}
