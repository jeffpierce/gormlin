import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGSnapshot } from '../bridge/generated/dag.gen';
import { createPushedReadController, type PushedReadController } from '../bridge/stateTopic';
import { adminErrorText } from '../admin/adminErrorText';
import { createLatestWorkQueue, type LatestWorkQueue } from '../jobs/jobsObservation';
import { jobsListReadFailed, observeJobsDetail, startJobsListRequest, useJobsListPaint, useJobsPanelOpen, type ListReceipt } from '../jobs/jobsListTiming';

type RunPage = { readonly snapshot: DAGSnapshot; readonly before?: number; readonly receipt: ListReceipt | null };

export function useAdminRunPage(client: HostClient, expanded: boolean, beforeSequence?: number) {
  const open = useJobsPanelOpen('admin_runs', expanded);
  const before = expanded ? beforeSequence : undefined;
  const [page, setPage] = useState<RunPage | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<unknown>(null);
  const latestPage = useRef<RunPage | null>(null);
  const owner = useRef<PushedReadController | null>(null);
  useEffect(() => {
    const controller = createPushedReadController(client, 'dag', async (guard) => {
      setLoading(true);
      const request = open && startJobsListRequest(open, before);
      try {
        const snapshot = await client.queryDAG({ limit: 32, hold_limit: 1, before_sequence: before }, request?.observeCorrelation);
        guard.check();
        const next = { snapshot, before, receipt: request ? { request, receivedAt: performance.now(), rows: snapshot.runs.length } : null };
        latestPage.current = next;
        setPage(next);
        setFailure(null);
      } catch (error) {
        if (!guard.isCurrent()) return;
        if (request) jobsListReadFailed(request, error, latestPage.current !== null);
        setFailure(error);
      } finally {
        if (guard.isCurrent()) setLoading(false);
      }
    }, { minGapMs: 500 });
    owner.current = controller;
    return () => { controller.dispose(); owner.current = null; };
  }, [client, before, open]);
  const refresh = useCallback(() => { void owner.current?.refresh().catch(() => undefined); }, []);
  const painted = useJobsListPaint(open, page?.receipt ?? null);
  const pageMatches = page !== null && page.before === before;
  const error = failure === null ? null : adminErrorText(failure, 'The host could not read job runs.');
  return { page: page?.snapshot, observedBefore: page?.before, pageMatches, loading, error, refresh, painted: pageMatches && painted?.request.cursor === (before ?? null) ? painted : null };
}

type RunDetail = { readonly id: string; readonly run?: DAGSnapshot['run']; readonly error?: string };

export function useAdminRunDetail(client: HostClient, runId: string, painted: ListReceipt | null) {
  const [detail, setDetail] = useState<RunDetail | null>(null);
  const target = painted ? runId : '';
  const wanted = useRef(target);
  wanted.current = target;
  const queue = useRef<LatestWorkQueue<{ id: string; receipt: ListReceipt }> | null>(null);
  useEffect(() => {
    let alive = true;
    const reader = createLatestWorkQueue(async ({ id, receipt }: { id: string; receipt: ListReceipt }) => {
      if (wanted.current !== id) return;
      try {
        const result = await client.queryDAG({ run_id: id, limit: 1, hold_limit: 1 }, observeJobsDetail(receipt, id));
        if (alive && wanted.current === id) setDetail({ id, run: result.run?.run_id === id ? result.run : undefined,
          error: result.run?.run_id === id ? undefined : 'The host did not return the selected run.' });
      } catch (failure) {
        if (alive && wanted.current === id) setDetail(previous => ({ id, run: previous?.id === id ? previous.run : undefined,
          error: adminErrorText(failure, 'The host could not read the selected run.') }));
      }
    }, (_older, newer) => newer, () => undefined);
    queue.current = reader;
    return () => { alive = false; reader.stop(); queue.current = null; };
  }, [client]);
  useEffect(() => {
    if (target && painted) void queue.current?.request({ id: target, receipt: painted });
  }, [client, target, painted]);
  return detail?.id === runId ? detail : null;
}
