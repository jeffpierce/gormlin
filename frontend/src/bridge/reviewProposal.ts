import type {
  ReviewFile, ReviewOrigin, ReviewProposal, ReviewRepositoryCapture, ReviewWorkerProposalOrigin, RunReviewSetOrigin,
} from './generated/review.gen';

// The Go ReviewProposal is one struct whose worker fields and run-set fields are
// mutually exclusive by origin. These two views name the exclusive shapes so a
// consumer can narrow once with isRunSetReview / isWorkerReview.
export type RunSetReviewProposal = ReviewProposal & {
  readonly origin: ReviewOrigin & { readonly run_review_set: RunReviewSetOrigin };
  readonly repository_captures: readonly ReviewRepositoryCapture[];
};
export type WorkerReviewProposal = ReviewProposal & {
  readonly origin?: ReviewOrigin & { readonly worker_proposal: ReviewWorkerProposalOrigin };
  readonly task_id: string; readonly attempt_id: string; readonly standing_agent_id: string;
  readonly repository: string; readonly base_commit: string; readonly files: readonly ReviewFile[];
};
export const isRunSetReview = (proposal: ReviewProposal): proposal is RunSetReviewProposal => proposal.origin?.kind === 'run_review_set';
export const isWorkerReview = (proposal: ReviewProposal): proposal is WorkerReviewProposal => !isRunSetReview(proposal);

/** What the page asks the editor or diff to open; not a host wire type. */
export interface ReviewOpenTarget { readonly path?: string; readonly location_id?: string; readonly digest?: string; readonly revision?: number }
