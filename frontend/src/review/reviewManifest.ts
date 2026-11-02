import { isRunSetReview, type ReviewOpenTarget, type WorkerReviewProposal } from '../bridge/reviewProposal';
import type { ReviewFile, ReviewProposal } from '../bridge/generated/review.gen';

export interface ReviewManifestFile extends ReviewFile { readonly location_id?: string; readonly repository: string }
export const reviewFileKey = (file: { readonly location_id?: string; readonly path: string }): string => file.location_id === undefined ? file.path : JSON.stringify([file.location_id, file.path]);
export const canApproveReview = (proposal: ReviewProposal): boolean => isRunSetReview(proposal) ? ['proposed', 'failed', 'interrupted', 'partially_landed'].includes(proposal.state) : proposal.state === 'proposed';
export const canRevertReview = (proposal: ReviewProposal): boolean => isRunSetReview(proposal) ? ['landed', 'partially_landed', 'partially_reverted', 'revert_interrupted'].includes(proposal.state) : proposal.state === 'landed';

/** Walk actual capture order without merging repositories or changing literal paths. */
export function reviewManifest(proposal: ReviewProposal): readonly ReviewManifestFile[] {
  return isRunSetReview(proposal)
    ? proposal.repository_captures.flatMap((capture) => capture.files.map((file) => ({ ...file, location_id: capture.location_id, repository: capture.repository })))
    : (proposal as WorkerReviewProposal).files.map((file) => ({ ...file, repository: (proposal as WorkerReviewProposal).repository }));
}

/** Resolve only within the confirmed proposal; catalog locations do not alter legacy manifests. */
export function resolveReviewRequestedFile(proposal: ReviewProposal, target: ReviewOpenTarget): ReviewManifestFile | undefined {
  if (target.path === undefined || (target.digest !== undefined && target.digest !== proposal.digest)
    || (target.revision !== undefined && proposal.revision < target.revision)) return undefined;
  if (isRunSetReview(proposal)) return reviewManifest(proposal).find((file) => file.path === target.path && file.location_id === target.location_id);
  // A catalog-qualified legacy request must name the exact immutable change.
  // Its actual single-repository Review member has no location_id on the wire.
  if (target.location_id !== undefined && (target.digest === undefined || target.revision === undefined)) return undefined;
  return reviewManifest(proposal).find((file) => file.path === target.path);
}
