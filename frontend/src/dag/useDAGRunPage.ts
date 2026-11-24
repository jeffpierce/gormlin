import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGRunSummariesPage } from '../bridge/generated/dag.gen';
import { createPushedReadController, ReadInvalidated, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { adminErrorText } from '../admin/adminErrorText';
import { jobsListReadFailed, startJobsListRequest, useJobsListPaint, useJobsPanelOpen, type JobsPanelName, type ListReceipt } from '../jobs/jobsListTiming';

type RunPage = { readonly snapshot: DAGRunSummariesPage; readonly before?: number; readonly beforeRunId?: string; readonly receipt: ListReceipt | null };

// A bounded retry handles publication during initial setup or an endpoint
// reconnect. When a slower backfill settles, the DAG push refreshes the page.
const readinessDelays = [100, 200, 400, 800, 1600, 2000];

function waitForPublication(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const done = () => { clearTimeout(timer); signal.removeEventListener('abort', done); resolve(); };
    const timer = setTimeout(done, ms);
    signal.addEventListener('abort', done, { once: true });
    if (signal.aborted) done();
  });
}

export function useDAGRunPage(client: HostClient, panel: JobsPanelName, visible: boolean, before?: number, enabled = true, beforeRunId?: string) {
  const open = useJobsPanelOpen(panel, visible);
  const observing = panel === 'admin_runs' || visible; // The closed Admin disclosure shows a peek.
  const [page, setPage] = useState<RunPage | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<{ open: typeof open; before?: number; beforeRunId?: string; text: string } | null>(null);
  const latestPage = useRef<RunPage | null>(null);
  const owner = useRef<PushedReadController | null>(null);

  useLayoutEffect(() => {
    if (!enabled || !observing) setLoading(false);
    if (!observing) return;
    const controller = createPushedReadController(client, 'dag', async (guard) => {
      if (!enabled && !guard.recovery) throw new ReadInvalidated();
      setLoading(true);
      let request: ReturnType<typeof startJobsListRequest> | null = null;
      try {
        for (let attempt = 0; ; attempt++) {
          guard.check();
          request = open && startJobsListRequest(open, beforeRunId ? `${before}:${beforeRunId}` : before);
          const snapshot = await client.queryDAGRunSummaries({ before_sequence: before, before_run_id: beforeRunId }, request?.observeCorrelation);
          guard.check();
          if (snapshot.state === 'ready') {
            const next = { snapshot, before, beforeRunId, receipt: request ? { request, receivedAt: performance.now(), rows: snapshot.runs.length } : null };
            latestPage.current = next;
            setPage(next);
            setFailure(null);
            return;
          }
          if (snapshot.state === 'loading' && attempt < readinessDelays.length) {
            await waitForPublication(readinessDelays[attempt]!, guard.signal);
            continue;
          }
          if (request) jobsListReadFailed(request, { code: snapshot.cause ?? snapshot.state }, latestPage.current !== null);
          setFailure({ open, before, beforeRunId, text: snapshot.state === 'loading' ? 'Job run summaries are still loading.' : 'The job run catalog is incomplete.' });
          return;
        }
      } catch (failure) {
        if (!guard.isCurrent()) return;
        if (request) jobsListReadFailed(request, failure, latestPage.current !== null);
        setFailure({ open, before, beforeRunId, text: adminErrorText(failure, 'The host could not read job runs.') });
        throw failure;
      } finally {
        if (guard.isCurrent()) setLoading(false);
      }
    }, { initialRead: false, minGapMs: 500 });
    owner.current = controller;
    return () => { controller.dispose(); owner.current = null; };
  }, [client, before, beforeRunId, open, enabled, observing]);

  const refresh = useCallback((context?: RecoveryContext) => owner.current?.refresh(context) ?? Promise.reject(new ReadInvalidated()), []);
  useEffect(() => {
    if (enabled && observing) void refresh().catch(() => undefined);
  }, [client, before, beforeRunId, open, enabled, observing, refresh]);
  const invalidate = useCallback(() => { owner.current?.invalidate(); setLoading(false); }, []);
  const pageMatches = page !== null && page.before === before && page.beforeRunId === beforeRunId;
  const painted = useJobsListPaint(open, pageMatches ? page.receipt : null);
  const error = failure?.open === open && failure.before === before && failure.beforeRunId === beforeRunId ? failure.text : null;
  return { page: page?.snapshot, observedBefore: page?.before, observedBeforeRunId: page?.beforeRunId, pageMatches, loading, error, refresh, invalidate, painted };
}
