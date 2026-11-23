import { useEffect, useMemo, useSyncExternalStore } from 'react';
import type { HostClient } from '../bridge/client';
import { childResultTextKey, ChildResultTextReader, type ChildResultTextTarget } from './childResultTextReader';

const readers = new WeakMap<HostClient, ChildResultTextReader>();
export function childResultTextReader(client: HostClient): ChildResultTextReader {
  let reader = readers.get(client);
  if (!reader) { reader = new ChildResultTextReader((id, includeRun) => client.readChildResultObservation(id, includeRun)); readers.set(client, reader); }
  return reader;
}

export function useChildResultText(client: HostClient, target: ChildResultTextTarget, enabled: boolean) {
  const reader = childResultTextReader(client), key = childResultTextKey(target);
  const entry = useMemo(() => reader.entry(target), [reader, key]);
  const state = useSyncExternalStore(entry.subscribe, entry.snapshot, entry.snapshot);
  useEffect(() => enabled ? entry.retain() : undefined, [enabled, entry]);
  return { ...state, retry: entry.retry };
}
