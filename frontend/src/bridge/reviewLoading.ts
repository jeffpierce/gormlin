import { useSyncExternalStore } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

let waiting = 0;
const listeners = new Set<() => void>();
const move = (by: 1 | -1) => { waiting += by; listeners.forEach((notify) => notify()); };

/** True while any review read is waiting for the host to finish reading the history. */
export const useReviewHistoryLoading = (): boolean => useSyncExternalStore(
  (notify) => { listeners.add(notify); return () => { listeners.delete(notify); }; },
  () => waiting > 0,
  () => false);

/** Runs a review read while the host waits for its retained history to load. */
export async function whileReviewHistoryLoads<T>(read: () => Promise<T>, label: string): Promise<T> {
  const started = Date.now();
  move(1);
  recordDiagnosticMetadata('review.history.waiting', { read: label }, 'info');
  try {
    return await read();
  } finally {
    recordDiagnosticMetadata('review.history.finished', { read: label, waited_ms: Date.now() - started }, 'info');
    move(-1);
  }
}
