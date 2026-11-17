import type { HostClient } from '../bridge/client';
import type { ReviewActionReceipt, ReviewFileDiff, ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { resolveReviewRequestedFile, reviewFileKey, reviewManifest, type ReviewManifestFile } from './reviewManifest';

export interface Detail {
  readonly view: string;
  readonly selected: string;
  readonly proposal: ReviewProposal | null;
  readonly actions: readonly ReviewActionReceipt[];
  readonly diffs: ReadonlyMap<string, ReviewFileDiff>;
  readonly requestedFile?: ReviewManifestFile & { readonly sequence?: number };
  readonly stale: boolean;
  readonly loading: boolean;
  readonly readError: string;
  readonly error: string;
}
export const blank = (view: string, selected: string, loading: boolean): Detail => ({
  view, selected, proposal: null, actions: [], diffs: new Map(),
  stale: loading, loading, readError: '', error: '',
});
export const messageOf = (cause: unknown, fallback: string) => cause instanceof Error ? cause.message
  : typeof cause === 'object' && cause !== null && 'message' in cause ? String(cause.message) : fallback;

/** One selected observation, used by every read trigger. No cache or mutation route. */
export async function readReviewDetail(client: HostClient, run: string, id: string,
  target: ReviewOpenTarget | undefined, sequence: number | undefined, check: () => void) {
  check();
  const reply = await client.reviewQuery({ action: 'proposal', proposal_id: id });
  check();
  const proposal = reply.proposal;
  if (!proposal || proposal.proposal_id !== id || proposal.run_id !== run)
    throw new Error('The selected change does not belong to this run.');
  if ((target?.digest !== undefined && proposal.digest !== target.digest)
    || (target?.revision !== undefined && proposal.revision < target.revision))
    throw new Error('The loaded review does not match the exact artifact change.');
  const requestedFile = target?.path === undefined ? undefined : resolveReviewRequestedFile(proposal, target);
  if (target?.path !== undefined && requestedFile === undefined)
    throw new Error('The selected artifact file is not in this retained change.');
  const diffs = new Map<string, ReviewFileDiff>();
  for (const file of reviewManifest(proposal)) {
    check();
    const result = await client.reviewQuery({ action: 'file', proposal_id: id, path: file.path,
      ...(file.location_id === undefined ? {} : { location_id: file.location_id }) });
    check();
    if (!result.diff) throw new Error('The retained diff was not returned.');
    // Each file reply carries its immutable proposal identity too.
    if (!result.proposal || result.proposal.proposal_id !== id || result.proposal.digest !== proposal.digest
      || result.proposal.run_id !== run)
      throw new Error('The retained diff identity changed while reading.');
    diffs.set(reviewFileKey(file), result.diff);
  }
  return { proposal, actions: reply.actions ?? [], diffs,
    requestedFile: requestedFile === undefined ? undefined : { ...requestedFile, sequence } };
}
