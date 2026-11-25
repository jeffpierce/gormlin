import { useCallback, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { isAgentStepJob } from './boardWork';

/** Recent shows this many rows at first, and each Show more adds this many below them. */
export const RECENT_PAGE = 20;
/** The most host pages (100 jobs each) one Show more reads looking for rows to add: many jobs are an agent's own
 * tool-step commands, which the Board leaves out, so one page can add none. */
const MAX_PAGES_PER_CLICK = 5;

const jobKey = (job: JobRecord) => `${job.job_id}/${job.job_attempt_id}`;
const recentJob = (job: JobRecord) => job.state === 'terminal';

interface Paging {
  readonly client: HostClient;
  /** How many Recent rows are shown. */
  readonly limit: number;
  /** Finished jobs older than the newest page, read by Show more. Only finished ones are kept: they no longer change. */
  readonly older: ReadonlyMap<string, JobRecord>;
  /** Where the next older page starts. Undefined after the first older read means the host has no older jobs. */
  readonly cursor?: string;
  readonly started: boolean;
}

const NONE: ReadonlyMap<string, JobRecord> = new Map();
const fresh = (client: HostClient): Paging => ({ client, limit: RECENT_PAGE, older: NONE, started: false });
const messageOf = (cause: unknown) => (cause instanceof Error && cause.message) || (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) || 'the host gave no reason';

/**
 * Recent's Show more. Each press shows RECENT_PAGE more rows below the ones on screen. Rows the Board already read
 * (the newest 100 jobs, every child agent, the runs) are shown first; when those run out it reads older jobs from the
 * host's jobs list, one 100-job page at a time from where the newest page ended (its next_cursor), and logs each read.
 */
export function useBoardRecentPages(client: HostClient) {
  const [state, setState] = useState<Paging>(() => fresh(client));
  const paging = state.client === client ? state : fresh(client);
  const pagingRef = useRef(paging); pagingRef.current = paging;
  const [newestCursor, setNewestCursor] = useState<string>();
  const newestRef = useRef(newestCursor); newestRef.current = newestCursor;
  const [reading, setReading] = useState(false);
  const readingRef = useRef(false);
  const [error, setError] = useState('');

  /** The Board's newest read: where it ended, and (once paging started) its finished jobs, so a job that drops out of
   * the newest 100 while older pages are shown stays on screen instead of falling into the gap between them. */
  const noteNewest = useCallback((rows: readonly JobRecord[], nextCursor: string | undefined) => {
    setNewestCursor(nextCursor);
    setState((current) => {
      if (current.client !== client || !current.started) return current;
      const older = new Map(current.older);
      for (const job of rows) if (recentJob(job)) older.set(jobKey(job), job);
      return { ...current, older };
    });
  }, [client]);

  /** The Board's jobs plus the older finished ones Show more read; the Board's own read wins for a job in both. */
  const withOlder = useCallback((jobs: readonly JobRecord[]): readonly JobRecord[] => {
    if (paging.older.size === 0) return jobs;
    const byKey = new Map(paging.older);
    for (const job of jobs) byKey.set(jobKey(job), job);
    return [...byKey.values()];
  }, [paging.older]);

  /** recentTotal is how many Recent rows the Board has now, shown or not. */
  const showMore = useCallback(async (recentTotal: number) => {
    if (readingRef.current) return;
    const current = pagingRef.current;
    const limit = current.limit + RECENT_PAGE;
    let cursor = current.started ? current.cursor : newestRef.current;
    if (recentTotal >= limit || !cursor) {
      setState({ ...current, limit });
      reportActiveUIEvent({ level: 'debug', event: 'board.recent.show_more', surface: 'board', fields: { source: 'already_read', shown: Math.min(limit, recentTotal), rows: recentTotal, older_left: Boolean(cursor) } });
      return;
    }
    readingRef.current = true; setReading(true); setError('');
    const older = new Map(current.older);
    let added = 0, pages = 0;
    try {
      while (cursor && pages < MAX_PAGES_PER_CLICK && recentTotal + added < limit) {
        const started = performance.now();
        const page = await client.jobsList({ limit: 100, cursor });
        pages += 1;
        const board = page.jobs.filter((job) => recentJob(job) && !isAgentStepJob(job)).length;
        for (const job of page.jobs) if (recentJob(job)) older.set(jobKey(job), job);
        added += board;
        cursor = page.next_cursor || undefined;
        reportActiveUIEvent({ level: 'info', event: 'board.recent.page.read', surface: 'board',
          fields: { page: pages, count: page.jobs.length, board_rows: board, older_left: Boolean(cursor), elapsed_ms: Math.round(performance.now() - started) } });
      }
    } catch (cause) {
      const message = messageOf(cause);
      setError(`Could not read older runs: ${message}`);
      reportActiveUIEvent({ level: 'warn', event: 'board.recent.page.failed', surface: 'board', cause: message, fields: { pages_read: pages, board_rows: added } });
    } finally {
      // What was read is shown even when a later page failed; the next press continues from where it stopped.
      if (pagingRef.current.client === client) setState({ client, limit, older, cursor, started: true });
      readingRef.current = false; setReading(false);
    }
  }, [client]);

  /** A job archived or deleted from a Recent row leaves the older pages too. */
  const forget = useCallback((jobId: string) => {
    setState((current) => {
      if (current.client !== client || ![...current.older.values()].some((job) => job.job_id === jobId)) return current;
      return { ...current, older: new Map([...current.older].filter(([, job]) => job.job_id !== jobId)) };
    });
  }, [client]);

  const olderLeft = paging.started ? Boolean(paging.cursor) : Boolean(newestCursor);
  return { limit: paging.limit, olderLeft, reading, error, noteNewest, withOlder, showMore, forget };
}
