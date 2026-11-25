import type { HostClient } from '../bridge/client';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const jobKey = (job: JobRecord) => `${job.job_id}/${job.job_attempt_id}`;

/**
 * The Board's jobs: every job that has not ended, however old, plus the newest page for Recent.
 * The host answers the first from its active set, so the cost does not grow with the retained jobs.
 * The newest page is read in the same round and wins when a job is in both: a job that ended between
 * the two reads shows as ended, not as running. nextCursor is where the newest page ended: Recent's Show more reads older jobs from there.
 */
export async function readBoardJobs(client: HostClient): Promise<{ rows: JobRecord[]; nextCursor?: string }> {
  const started = performance.now();
  const unfinished: JobRecord[] = [];
  const cursors = new Set<string>();
  let pages = 0;
  const readUnfinished = async () => {
    let cursor: string | undefined;
    do {
      const page = await client.jobsList({ limit: 100, state: 'unfinished', cursor });
      pages += 1;
      unfinished.push(...page.jobs);
      cursor = page.next_cursor;
      if (cursor && cursors.has(cursor)) throw new Error('The command jobs cursor did not advance.');
      if (cursor) cursors.add(cursor);
    } while (cursor);
  };
  const [, newest] = await Promise.all([readUnfinished(), client.jobsList({ limit: 100 })]);
  pages += 1;
  const byKey = new Map<string, JobRecord>();
  for (const job of unfinished) byKey.set(jobKey(job), job);
  for (const job of newest.jobs) byKey.set(jobKey(job), job);
  // Newest first, as the host lists them, whichever read a job came from.
  const rows = [...byKey.values()].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || (a.job_id < b.job_id ? 1 : -1));
  reportActiveUIEvent({ level: 'debug', event: 'board.jobs.read', surface: 'board',
    fields: { pages, rows: rows.length, unfinished: unfinished.length, newest: newest.jobs.length, elapsed_ms: Math.round(performance.now() - started) } });
  return { rows, nextCursor: newest.next_cursor || undefined };
}

/**
 * loadingNote is the host's plain-words answer that the list is still loading after start; rows are then what it already had.
 * Every page is read: the host lists children newest first but has no cheap way to list only the active ones (a child's state
 * is read from its own invocation record), and an active child can be older than the first page. The host reads its retained
 * inventory once per walk (the cursor names the walk), so the later pages cost only their rows.
 */
export async function readBoardRoster(client: HostClient): Promise<{ rows: WorkerRosterRow[]; loadingNote: string }> {
  const started = performance.now();
  const rows: WorkerRosterRow[] = [];
  let loadingNote = '';
  let pages = 0;
  const cursors = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await client.readWorkerRoster(cursor);
    if (!page.available) throw new Error('The worker roster is unavailable.');
    pages += 1;
    rows.push(...page.rows);
    if (page.loading) loadingNote = page.loading_note || 'Child agents are still loading.';
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) throw new Error('The child agents cursor did not advance.');
    if (cursor) cursors.add(cursor);
  } while (cursor);
  reportActiveUIEvent({ level: 'debug', event: 'board.roster.read', surface: 'board',
    fields: { pages, rows: rows.length, loading: loadingNote !== '', elapsed_ms: Math.round(performance.now() - started) } });
  return { rows, loadingNote };
}