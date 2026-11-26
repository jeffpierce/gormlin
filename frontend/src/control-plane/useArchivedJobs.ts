import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ArchivedJob, ArchivedJobPage } from '../bridge/generated/jobFiles.gen';
import type { UISurface } from '../bridge/generated/uiEvent.gen';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { archiveItemGone, deleteArchivedMonth, isMonthlyArchiveJob } from '../shell/archiveMonths';

const messageOf = (cause: unknown, fallback: string): string =>
  typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message ? cause.message : fallback;

/** The Archived view. It reads the archive when opened, when the Board is shown again or the window comes back into focus while it is open, on Refresh,
 * after its own actions, and on a jobs push after a failed read; never on a timer. Files a person deletes by hand
 * (ruling gormlin:198) drop out on the next read. */
export function useArchivedJobs(client: HostClient, onRestored?: () => void, boardActive = true, surface: UISurface = 'board') {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<ArchivedJobPage | undefined>();
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [failedActions, setFailedActions] = useState<Readonly<Record<string, { verb: 'Unarchive' | 'Delete'; month?: string }>>>({});
  const [rowErrors, setRowErrors] = useState<Readonly<Record<string, string>>>({});
  const [review, setReview] = useState<ArchivedJob>();
  const [reviewError, setReviewError] = useState('');
  const [reviewLoading, setReviewLoading] = useState(false);
  const [monthResult, setMonthResult] = useState('');
  const [monthBusy, setMonthBusy] = useState(false);
  const reviewSequence = useRef(0);
  const listSequence = useRef(0);
  useLayoutEffect(() => { reviewSequence.current += 1; listSequence.current += 1; setPage(undefined); setError(''); setLoading(false); setLoadingMore(false); setReview(undefined); setReviewError(''); setReviewLoading(false); return () => { reviewSequence.current += 1; listSequence.current += 1; }; }, [client]);

  const reviewChild = useCallback(async (id: string) => {
    const sequence = ++reviewSequence.current;
    setReview(undefined); setReviewError(''); setReviewLoading(true);
    try {
      const reply = await client.jobsArchivedChildReview(id);
      if (sequence === reviewSequence.current) setReview(reply.job);
    } catch (cause) {
      if (sequence === reviewSequence.current) setReviewError(messageOf(cause, 'The archived child could not be reviewed.'));
    } finally { if (sequence === reviewSequence.current) setReviewLoading(false); }
  }, [client]);

  // A failed archive read is not drawn: the page keeps what it showed, the failure is logged once per cause,
  // and the open archive reads again on the next jobs push (below).
  const failed = useCallback((cause: unknown) => { const text = messageOf(cause, 'the host gave no reason'); setError(text); reportBoardReadFailure('archive', text); }, []);
  const load = useCallback(async () => {
    const sequence = ++listSequence.current; setLoading(true); setLoadingMore(false);
    try { const next = await client.jobsArchivedPage(); if (sequence === listSequence.current) { setPage(next); setError(''); reportBoardReadRecovered('archive'); } }
    catch (cause) { if (sequence === listSequence.current) failed(cause); }
    finally { if (sequence === listSequence.current) setLoading(false); }
  }, [client, failed]);
  useEffect(() => {
    if (!open || !error) return undefined;
    return subscribeStateTopic(client, 'jobs', () => { void load(); });
  }, [open, error, client, load]);
  // The archive changes behind an open view (the storage sweep, a person deleting files by hand): coming back to the
  // Board or to the window reads it again.
  const wasActive = useRef(boardActive);
  useEffect(() => {
    const shown = boardActive && !wasActive.current;
    wasActive.current = boardActive;
    if (shown && open) void load();
  }, [boardActive, open, load]);
  useEffect(() => {
    if (!open || !boardActive) return undefined;
    const reread = () => { if (document.visibilityState === 'visible') void load(); };
    window.addEventListener('focus', reread);
    document.addEventListener('visibilitychange', reread);
    return () => { window.removeEventListener('focus', reread); document.removeEventListener('visibilitychange', reread); };
  }, [boardActive, open, load]);

  // A page after the first answers only for the archive it was cut from. When the archive changed meanwhile (the host
  // refuses the cursor, or the page's count moved or repeats a job) the list starts again from the top: nothing is
  // drawn as an error, and the restart is logged with its cause.
  const restart = useCallback((cause: string) => {
    reportActiveUIEvent({ level: 'info', event: 'board.archive.restarted', surface, cause, fields: { source: 'archive' } });
    void load();
  }, [load, surface]);
  const loadMore = useCallback(async () => {
    if (!page?.has_more || !page.next_cursor || loading || loadingMore) return;
    const sequence = ++listSequence.current; setLoadingMore(true);
    try {
      const next = await client.jobsArchivedPage(page.next_cursor);
      if (sequence !== listSequence.current) return;
      if (next.cursor_reset) { setPage(next); setError(''); return; }
      const ids = new Set(page.jobs.map((job) => job.id));
      if (next.total !== page.total || next.total_exact !== page.total_exact || next.jobs.some((job) => { if (ids.has(job.id)) return true; ids.add(job.id); return false; })) {
        restart('the archive changed between pages (count moved or a job repeated)');
        return;
      }
      setPage({ ...next, jobs: [...page.jobs, ...next.jobs] }); setError('');
    } catch (cause) { if (sequence === listSequence.current) restart(messageOf(cause, 'the next page could not be read')); }
    finally { if (sequence === listSequence.current) setLoadingMore(false); }
  }, [client, page, loading, loadingMore, restart]);

  const toggle = useCallback(() => {
    if (open) { reviewSequence.current += 1; listSequence.current += 1; setLoading(false); setLoadingMore(false); setReview(undefined); setReviewError(''); setReviewLoading(false); setOpen(false); return; }
    setOpen(true); void load();
  }, [open, load]);

  /** Called after a Recent-row action moved a job into (or out of) the archive. */
  const changed = useCallback(() => { reviewSequence.current += 1; setReview(undefined); setReviewError(''); setReviewLoading(false); if (open) void load(); }, [open, load]);

  const act = useCallback(async (id: string, verb: 'Unarchive' | 'Delete', month?: string) => {
    reviewSequence.current += 1; setReview(undefined); setReviewError(''); setReviewLoading(false);
    setBusy((current) => new Set(current).add(id));
    setRowErrors((current) => { const next = { ...current }; delete next[id]; return next; });
    try {
      if (verb === 'Unarchive') await client.jobsUnarchive(id); else await client.jobsDelete(id, month);
      setFailedActions((current) => { const next = { ...current }; delete next[id]; return next; });
    } catch (cause) {
      if (archiveItemGone(cause)) {
        setFailedActions((current) => { const next = { ...current }; delete next[id]; return next; });
        return;
      }
      setFailedActions((current) => ({ ...current, [id]: { verb, month } }));
      setRowErrors((current) => ({ ...current, [id]: `${verb} failed: ${messageOf(cause, 'the host gave no reason')}` }));
    } finally {
      await load(); onRestored?.();
      setBusy((current) => { const next = new Set(current); next.delete(id); return next; });
    }
  }, [client, load, onRestored]);

  /** Delete this month: every archived job filed under month, each through its own delete (archiveMonths.ts). */
  const removeMonth = useCallback(async (month: string) => {
    setMonthBusy(true);
    setMonthResult('');
    try {
      const result = await deleteArchivedMonth<ArchivedJob>({
        month, noun: 'archived jobs', surface,
        readPage: async (cursor) => {
          const next = await client.jobsArchivedPage(cursor || undefined);
          if (next.has_more && !next.next_cursor) throw new Error('The archive did not provide the next page.');
          return { rows: next.jobs, next: next.next_cursor ?? '', reset: next.cursor_reset };
        },
        monthOf: (job) => job.month, includesRow: isMonthlyArchiveJob, idOf: (job) => job.id, nameOf: (job) => job.title || 'Untitled job',
        remove: (id) => client.jobsDelete(id, month), causeOf: (cause) => messageOf(cause, 'The request could not be completed.'),
      });
      setMonthResult(result);
      await load(); onRestored?.();
    } finally { setMonthBusy(false); }
  }, [client, load, onRestored, surface]);

  return { open, page, loading, loadingMore, error, busy, rowErrors, toggle, changed, load, loadMore, review, reviewError, reviewLoading, reviewChild, monthResult, monthBusy, removeMonth,
    retry: (id: string) => { const failed = failedActions[id]; if (failed) void act(id, failed.verb, failed.month); },
    unarchive: (id: string) => act(id, 'Unarchive'), remove: (id: string, month?: string) => act(id, 'Delete', month) };
}
