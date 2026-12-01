import { useSyncExternalStore } from 'react';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';
import { causeTypeOf } from './refusalCause';

/**
 * The host reads the retained review history in the background after startup, so a review
 * request made in the first seconds is answered "still loading" (cause_type
 * 'startup-incomplete', internal/review/load_gate.go). That is not an error: the read waits and asks
 * again until the history is there, and the review panes say so in plain words.
 */
const RETRY_MS = 1500;      // the host's own retry_after for this answer
const GIVE_UP_MS = 90_000;  // a load that long has failed; the real cause is then shown as the read error

let waiting = 0;
const listeners = new Set<() => void>();
const move = (by: 1 | -1) => { waiting += by; listeners.forEach((notify) => notify()); };

/** True while any review read is waiting for the host to finish reading the history. */
export const useReviewHistoryLoading = (): boolean => useSyncExternalStore(
  (notify) => { listeners.add(notify); return () => { listeners.delete(notify); }; },
  () => waiting > 0,
  () => false);

/** Runs a review read; while the host answers that history is still loading, waits and reads again. */
export async function whileReviewHistoryLoads<T>(read: () => Promise<T>, label: string): Promise<T> {
  const started = Date.now();
  let counted = false;
  try {
    for (;;) {
      try {
        const reply = await read();
        if (counted) recordDiagnosticMetadata('review.history.loaded', { read: label, waited_ms: Date.now() - started }, 'info');
        return reply;
      } catch (cause) {
        if (causeTypeOf(cause) !== 'startup-incomplete' || Date.now() - started > GIVE_UP_MS) throw cause;
        if (!counted) {
          counted = true;
          move(1);
          recordDiagnosticMetadata('review.history.loading', { read: label }, 'info');
        }
        await new Promise<void>((resolve) => setTimeout(resolve, RETRY_MS));
      }
    }
  } finally {
    if (counted) move(-1);
  }
}
