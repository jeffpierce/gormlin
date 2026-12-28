import type { HostClient } from '../bridge/client';
import type { ReviewActionReceipt, ReviewFileDiff, ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { resolveReviewRequestedFile, type ReviewManifestFile } from './reviewManifest';
import { REVIEW_DIFF_FIRST_ROWS } from './reviewDiffWindow';

export interface Detail {
  readonly view: string;
  readonly selected: string;
  readonly proposal: ReviewProposal | null;
  readonly actions: readonly ReviewActionReceipt[];
  readonly requestedFile?: ReviewManifestFile & { readonly sequence?: number };
  readonly stale: boolean;
  readonly loading: boolean;
  readonly readError: string;
  readonly error: string;
}
export const blank = (view: string, selected: string, loading: boolean): Detail => ({
  view, selected, proposal: null, actions: [],
  stale: loading, loading, readError: '', error: '',
});
export const messageOf = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message
  : typeof cause === 'object' && cause !== null && 'message' in cause ? String(cause.message) : fallback;

/** One selected observation, used by every read trigger: the change and its file index. Each file's diff is read as
 * it comes near the visible part of the pane (useNearDiffs). */
export async function readReviewDetail(client: HostClient, run: string, id: string,
  target: ReviewOpenTarget | undefined, sequence: number | undefined, check: () => void) {
  check();
  const reply = await client.reviewQuery({ action: 'proposal', proposal_id: id });
  check();
  const proposal = reply.proposal;
  if (!proposal || proposal.proposal_id !== id || proposal.run_id !== run)
    throw new Error('The selected change does not belong to this run.');

  const requestedFile = target?.path === undefined ? undefined : resolveReviewRequestedFile(proposal, target);
  if (target?.path !== undefined && requestedFile === undefined)
    throw new Error('The selected artifact file is not in this retained change.');
  return { proposal, actions: reply.actions ?? [],
    requestedFile: requestedFile === undefined ? undefined : { ...requestedFile, sequence } };
}

/** The first page of one file's diff; the rest of a long one is read as it is asked for (readReviewDiffRows). */
export const readReviewDiff = (client: HostClient, proposal: ReviewProposal, file: ReviewManifestFile): Promise<ReviewFileDiff> =>
  readDiffPage(client, proposal, file, 0, REVIEW_DIFF_FIRST_ROWS);

/** One later page of a file's diff. A published change never holds other content under the same id. */
export const readReviewDiffRows = async (client: HostClient, proposal: ReviewProposal, file: ReviewManifestFile, offset: number, limit: number) =>
  (await readDiffPage(client, proposal, file, offset, limit)).lines;

async function readDiffPage(client: HostClient, proposal: ReviewProposal, file: ReviewManifestFile, offset: number, limit: number): Promise<ReviewFileDiff> {
  const result = await client.reviewQuery({ action: 'file', proposal_id: proposal.proposal_id, path: file.path, offset, limit,
    ...(file.location_id === undefined ? {} : { location_id: file.location_id }) });
  if (!result.diff || !result.proposal || result.proposal.proposal_id !== proposal.proposal_id)
    throw new Error('The retained diff was not returned.');

  if ((result.diff.offset ?? 0) !== offset)
    throw new Error(`The host returned rows from ${result.diff.offset ?? 0}, not from ${offset}.`);
  return result.diff;
}
