import type { UsageSummaryClient } from '../usage/usageRequests';
import type { UsageSummaryReply } from '../usage/usageWire';

export interface JobsUsageScope {
  readonly conversationId: string;
  readonly since: string;
  readonly lifecycle: string;
  readonly active: boolean;
}
export interface JobsUsageReading {
  readonly scope: string;
  readonly reply: UsageSummaryReply | null;
  readonly error: string | null;
  readonly loading: boolean;
}
interface Clock {
  now(): string;
  after(delay: number, callback: () => void): () => void;
}
const clock: Clock = {
  now: () => new Date().toISOString(),
  after: (delay, callback) => { const timer = globalThis.setTimeout(callback, delay); return () => globalThis.clearTimeout(timer); },
};
export const jobsUsageScopeKey = (scope: Pick<JobsUsageScope, 'conversationId' | 'since'>) => JSON.stringify([scope.conversationId, scope.since]);
export const emptyJobsUsageReading: JobsUsageReading = { scope: '', reply: null, error: null, loading: false };

/** One selected attempt's serial reads. Lifecycle invalidation queues behind an
 * outstanding read; its superseded reply cannot overwrite the newer scope.
 * Terminal settlement retries are bounded, and never depend on billing data. */
export function createJobsUsageReader(client: UsageSummaryClient, publish: (reading: JobsUsageReading) => void, timing: Clock = clock) {
  let scope: JobsUsageScope | undefined;
  let reading = emptyJobsUsageReading;
  let generation = 0;
  let inFlight = false;
  let queued = false;
  let disposed = false;
  let terminalReads = 0;
  let cancelTimer: (() => void) | undefined;
  const emit = (next: JobsUsageReading) => { reading = next; publish(next); };
  const cancelPoll = () => { cancelTimer?.(); cancelTimer = undefined; };
  const settled = () => {
    const reply = reading.reply;
    if (!reply || reading.error || reply.totals.attempts === 0) return false;
    const pending = reply.totals.token_coverage?.pending_attempts;
    return pending === undefined ? reply.attempts.length > 0 && reply.attempts.every((attempt) => attempt.finished_at !== null) : pending === 0;
  };
  const refresh = async (): Promise<void> => {
    if (disposed || !scope) return;
    if (inFlight) { queued = true; return; }
    cancelPoll();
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
        else if (scope && version === generation) {
          if (!selected.active) terminalReads++;
          if (scope.active || (!settled() && terminalReads < 4)) cancelTimer = timing.after(5_000, () => { void refresh(); });
        }
      }
    }
  };
  return {
    update(next: JobsUsageScope) {
      if (disposed) return;
      if (scope && jobsUsageScopeKey(scope) === jobsUsageScopeKey(next) && scope.lifecycle === next.lifecycle && scope.active === next.active) return;
      const changedScope = !scope || jobsUsageScopeKey(scope) !== jobsUsageScopeKey(next);
      generation++; scope = next; terminalReads = 0; cancelPoll();
      if (changedScope) emit({ ...emptyJobsUsageReading, scope: jobsUsageScopeKey(next), loading: true });
      void refresh();
    },
    dispose() { disposed = true; generation++; queued = false; cancelPoll(); },
  };
}

export function jobsUsageCoverageState({ reply, error, loading }: JobsUsageReading): 'loading' | 'no-data' | 'unavailable' | 'stale' | 'applied' {
  if (error) return reply ? 'stale' : 'unavailable';
  if (!reply) return loading ? 'loading' : 'no-data';
  if (reply.totals.attempts === 0) return 'no-data';
  if (reply.totals.unknown_attempts > 0) return 'stale';
  if (reply.totals.partial_attempts > 0) return 'stale';
  return 'applied';
}
