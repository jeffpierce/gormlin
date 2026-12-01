import { useCallback, useEffect, useRef, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { HeldJobResultSummary, JobResultResolutionChoice } from '../bridge/generated/jobs.gen';

function errorMessage(cause: unknown): string {
  if (typeof cause !== 'object' || cause === null) return cause instanceof Error ? cause.message : 'The choice could not be saved.';
  const detail = 'cause_detail' in cause && typeof cause.cause_detail === 'string' ? cause.cause_detail : '';
  const nested = 'cause' in cause && typeof cause.cause === 'object' && cause.cause !== null && 'underlying_cause' in cause.cause
    ? (cause.cause as { underlying_cause?: { type?: unknown } }).underlying_cause?.type : undefined;
  const type = detail || (typeof nested === 'string' ? nested : '');
  if (type === 'parent_work_ended') return 'The conversation has ended, so this result can’t be delivered.';
  if (type === 'parent_conversation_gone') return 'The conversation was deleted, so this result can’t be delivered.';
  if (type === 'parent_status_unreadable') return 'The conversation status could not be checked. Try again later.';
  if (type === 'manual_inbox_unavailable') return 'Chat is unavailable right now. Try again later.';
  return 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The choice could not be saved.';
}

/** Jobs view for results that need an operator decision after delivery became uncertain. */
export function HeldJobResults({ client, jobId, enabled = true }: { readonly client: HostClient | undefined; readonly jobId?: string; readonly enabled?: boolean }): ReactElement | null {
  const [results, setResults] = useState<readonly HeldJobResultSummary[]>([]);
  const [readError, setReadError] = useState('');
  const [actionError, setActionError] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);
  const busyRef = useRef<string | null>(null);
  const mounted = useRef(false);
  const refresh = useCallback(async (): Promise<void> => {
    if (!enabled || client === undefined) { setResults([]); return; }
    try {
      const page = await client.jobsHeldResults();
      if (mounted.current) { setResults(page.results); setReadError(''); }
    } catch (cause: unknown) {
      if (mounted.current) setReadError(errorMessage(cause));
    }
  }, [client, enabled]);
  useEffect(() => { mounted.current = true; void refresh(); return () => { mounted.current = false; }; }, [refresh]);
  const resolve = async (row: HeldJobResultSummary, choice: JobResultResolutionChoice): Promise<void> => {
    if (busyRef.current !== null || client === undefined) return;
    busyRef.current = row.result_id; setBusyId(row.result_id); setActionError('');
    try {
      await client.jobsHeldResultResolve(row.result_id, choice);
    } catch (cause: unknown) {
      setActionError(errorMessage(cause));
    } finally {
      await refresh();
      busyRef.current = null; setBusyId(null);
    }
  };
  const visibleResults = jobId === undefined ? results : results.filter((row) => row.job_id === jobId);
  if (!enabled || (visibleResults.length === 0 && !readError)) return null;
  return <section className="jobs__held-results" aria-labelledby="held-results-heading">
    <h2 id="held-results-heading">Results needing a choice</h2>
    {readError ? <p role="alert">Held results could not be refreshed: {readError}</p> : null}
    {visibleResults.map((row) => <article className="jobs__held-result" key={row.result_id} aria-busy={busyId === row.result_id || undefined}>
      {jobId === undefined ? <p className="jobs__held-result-job">Result of job {row.job_id.slice(0, 8)}</p> : null}
      <p>The chat may already have this result. Delivering it can add a duplicate.</p>
      {row.parent_status.state === 'ended' ? <p>The conversation has ended; delivery may be refused.</p> : null}
      <div className="jobs__held-result-actions">
        <button type="button" aria-label="Deliver to chat" disabled={busyId !== null || client === undefined} onClick={() => void resolve(row, 'deliver')}>Deliver to chat</button>
        <button type="button" aria-label="Dismiss" disabled={busyId !== null || client === undefined} onClick={() => void resolve(row, 'dismiss')}>Dismiss</button>
      </div>
      {actionError ? <p role="alert">{actionError}</p> : null}
      {busyId === row.result_id ? <p role="status">Saving your choice and refreshing results…</p> : null}
    </article>)}
  </section>;
}
