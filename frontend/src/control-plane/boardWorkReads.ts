import type { HostClient } from '../bridge/client';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';

/** Read every page: older active work must remain reachable even behind recent completions. */
export async function readBoardJobs(client: HostClient): Promise<JobRecord[]> {
  const rows: JobRecord[] = [];
  const cursors = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await client.jobsList({ limit: 100, cursor });
    rows.push(...page.jobs);
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) throw new Error('The command jobs cursor did not advance.');
    if (cursor) cursors.add(cursor);
  } while (cursor);
  return rows;
}

/** loadingNote is the host's plain-words answer that the list is still loading after start; rows are then what it already had. */
export async function readBoardRoster(client: HostClient): Promise<{ rows: WorkerRosterRow[]; loadingNote: string }> {
  const rows: WorkerRosterRow[] = [];
  let loadingNote = '';
  const cursors = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await client.readWorkerRoster(cursor);
    if (!page.available) throw new Error('The worker roster is unavailable.');
    rows.push(...page.rows);
    if (page.loading) loadingNote = page.loading_note || 'Child agents are still loading.';
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) throw new Error('The child agents cursor did not advance.');
    if (cursor) cursors.add(cursor);
  } while (cursor);
  return { rows, loadingNote };
}
