import type { RunArtifactFile, RunArtifactsReply } from '../bridge/generated/review.gen';
import type { RunArtifactsClient } from '../bridge/runArtifactsClient';

export const ARTIFACT_READ_SUPERSEDED = Symbol('artifact read superseded');
export interface RunArtifactsSnapshot extends Omit<RunArtifactsReply, 'has_more' | 'next_cursor'> { readonly pages: number }
const metadata = (page: RunArtifactsReply) => JSON.stringify([page.run_id, page.snapshot_id, page.catalog_revision, page.observed_at,
  page.file_count ?? null, page.uncommitted_count ?? null, page.resource_count ?? null, page.source_set_id ?? null, page.source_set_digest ?? null, page.resources, page.issues, page.open_receipts]);

/**
 * Complete one immutable catalog snapshot; rows never establish the header totals. `refresh` asks the host to
 * observe the working tree again for the first page; later pages read the same snapshot.
 */
export async function readRunArtifactsSnapshot(client: Pick<RunArtifactsClient, 'queryRunArtifacts'>, runId: string, current: () => boolean, refresh = false): Promise<RunArtifactsSnapshot> {
  let first: RunArtifactsReply | undefined;
  let cursor: string | undefined;
  let pages = 0;
  const files: RunArtifactFile[] = [];
  const fileKeys = new Set<string>();
  do {
    if (!current()) throw ARTIFACT_READ_SUPERSEDED;
    const page = await client.queryRunArtifacts({ run_id: runId, ...(first ? { snapshot_id: first.snapshot_id } : refresh ? { refresh: true } : {}), ...(cursor ? { cursor } : {}) });
    if (!current()) throw ARTIFACT_READ_SUPERSEDED;
    if (page.run_id !== runId || (first && metadata(page) !== metadata(first))) throw new Error('Artifact pages did not belong to the same catalog snapshot.');
    first ??= page;
    for (const file of page.files) {
      const key = JSON.stringify([file.group, file.artifact_id]);
      if (fileKeys.has(key)) throw new Error('The artifact snapshot repeated a file row across pages.');
      fileKeys.add(key); files.push(file);
    }
    pages += 1;
    if (!page.has_more) break;
    if (!page.next_cursor || !/^[1-9][0-9]*$/.test(page.next_cursor) || !Number.isSafeInteger(Number(page.next_cursor)) || Number(page.next_cursor) <= Number(cursor ?? 0)) throw new Error('The artifact snapshot cursor did not advance.');
    cursor = page.next_cursor;
  } while (true);
  const { has_more: _more, next_cursor: _next, ...snapshot } = first;
  return { ...snapshot, files, pages };
}
