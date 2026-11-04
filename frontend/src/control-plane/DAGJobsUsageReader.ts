import { subscribeStateTopic } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import type { UsageSummaryClient } from '../usage/usageClient';
import type { UsageSummaryView } from '../usage/usageClient';

export interface JobsUsageScope {
  readonly conversationId: string;
  readonly since: string;
  readonly lifecycle: string;
  readonly active: boolean;
}
export interface JobsUsageReading {
  readonly scope: string;
  readonly reply: UsageSummaryView | null;
  readonly error: string | null;
  readonly loading: boolean;
}
type TopicClient = Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;
interface Clock {
  now(): string;
  /** Calls back whenever the host reports that usage moved; returns the unsubscribe. */
  changed(callback: () => void): () => void;
}
const hostClock = (client: TopicClient): Clock => ({
  now: () => new Date().toISOString(),
  changed: (callback) => subscribeStateTopic(client, 'usage', () => callback()),
});
export const jobsUsageScopeKey = (scope: Pick<JobsUsageScope, 'conversationId' | 'since'>) => JSON.stringify([scope.conversationId, scope.since]);
export const emptyJobsUsageReading: JobsUsageReading = { scope: '', reply: null, error: null, loading: false };

/** One selected attempt's serial reads. Lifecycle invalidation queues behind an
 * outstanding read; its superseded reply cannot overwrite the newer scope.
 * Terminal settlement retries are bounded, and never depend on billing data. */
export function createJobsUsageReader(client: UsageSummaryClient & TopicClient, publish: (reading: JobsUsageReading) => void, timing: Clock = hostClock(client)) {
  let scope: JobsUsageScope | undefined;
  let reading = emptyJobsUsageReading;
  let generation = 0;
  let inFlight = false;
  let queued = false;
  let disposed = false;
  let unsubscribe: (() => void) | undefined;
  const emit = (next: JobsUsageReading) => { reading = next; publish(next); };
  const stopListening = () => { unsubscribe?.(); unsubscribe = undefined; };
  const settled = () => {
    const reply = reading.reply;
    if (!reply || reading.error || reply.totals.attempts === 0) return false;
    const pending = reply.totals.token_coverage?.pending_attempts;
    return pending === undefined ? reply.attempts.length > 0 && reply.attempts.every((attempt) => attempt.finished_at !== null) : pending === 0;
  };
  const refresh = async (): Promise<void> => {
    if (disposed || !scope) return;
    if (inFlight) { queued = true; return; }
    inFlight = true;
    const selected = scope;
    const version = generation;
    emit({ ...reading, loading: true });
    const windowStart = Number.isFinite(Date.parse(selected.since)) ? selected.since : undefined;
    try {
      const reply = await client.usageSummary({ filter: { conversation_id: selected.conversationId },
        ...(windowStart ? { window_start: windowStart, window_end: timing.now() } : {}), limit: 25 });
      if (disposed || version !== generation) return;
      if (reply.error) throw new Error(reply.error.message);
      emit({ scope: jobsUsageScopeKey(selected), reply, error: null, loading: false });
    } catch (cause) {
      if (!disposed && version === generation) emit({ ...reading, loading: false,
        error: cause instanceof Error ? cause.message : 'Cost and coverage evidence was unavailable.' });
    } finally {
      inFlight = false;
      if (!disposed) {
        if (queued) { queued = false; void refresh(); }
      }
    }
  };
  return {
    update(next: JobsUsageScope) {
      if (disposed) return;
      if (scope && jobsUsageScopeKey(scope) === jobsUsageScopeKey(next) && scope.lifecycle === next.lifecycle && scope.active === next.active) return;
      const changedScope = !scope || jobsUsageScopeKey(scope) !== jobsUsageScopeKey(next);
      generation++; scope = next;
      // An active attempt, or a finished one whose usage is not complete yet, is read again when the host reports usage
      // moving; a settled attempt reads nothing more.
      unsubscribe ??= timing.changed(() => { if (scope && (scope.active || !settled())) void refresh(); });
      if (changedScope) emit({ ...emptyJobsUsageReading, scope: jobsUsageScopeKey(next), loading: true });
      void refresh();
    },
    dispose() { disposed = true; generation++; queued = false; stopListening(); },
  };
}

export function jobsUsageCoverageState({ reply, error, loading }: JobsUsageReading): 'loading' | 'no-data' | 'unavailable' | 'stale' | 'applied' {
  if (error) return reply ? 'stale' : 'unavailable';
  if (!reply) return loading ? 'loading' : 'no-data';
  if (reply.totals.attempts === 0 || reply.totals.unobserved_attempts > 0) return 'no-data';
  if (reply.totals.partial_attempts > 0) return 'stale';
  return 'applied';
}
