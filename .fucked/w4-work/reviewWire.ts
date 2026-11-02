import type { ReviewRepositoryCapture, RunReviewSourceReference, RunSetReviewOrigin, WorkerReviewOrigin } from './runReviewWire';

export interface ReviewFile {
  readonly path: string; readonly disposition: 'added' | 'modified' | 'deleted' | 'unchanged';
  readonly before_sha256: string; readonly after_sha256: string;
  readonly before_mode: string; readonly after_mode: string;
  readonly binary: boolean; readonly added: number; readonly removed: number;
  readonly sources?: readonly RunReviewSourceReference[];
}
interface ReviewProposalBase {
  readonly supersedes_proposal_id?: string;
  readonly proposal_id: string; readonly run_id: string; readonly intent: string;
  readonly state: 'proposed' | 'changes_requested' | 'rejected' | 'approved' | 'landing' | 'landed' | 'partially_landed' | 'failed' | 'interrupted' | 'revert_queued' | 'reverting' | 'reverted' | 'partially_reverted' | 'revert_interrupted';
  readonly revision: number; readonly created_at: string; readonly digest: string;
}
export interface WorkerReviewProposal extends ReviewProposalBase {
  readonly origin?: WorkerReviewOrigin;
  readonly task_id: string; readonly attempt_id: string; readonly standing_agent_id: string;
  readonly agent_display_name?: string; readonly task_title?: string;
  readonly repository: string; readonly base_commit: string; readonly files: readonly ReviewFile[];
  readonly repository_captures?: never;
}
export interface RunSetReviewProposal extends ReviewProposalBase {
  readonly origin: RunSetReviewOrigin;
  readonly repository_captures: readonly ReviewRepositoryCapture[];
  readonly task_id?: never; readonly attempt_id?: never; readonly standing_agent_id?: never;
  readonly agent_display_name?: never; readonly task_title?: never;
  readonly repository?: never; readonly base_commit?: never; readonly files?: never;
}
export type ReviewProposal = WorkerReviewProposal | RunSetReviewProposal;
export const isRunSetReview = (proposal: ReviewProposal): proposal is RunSetReviewProposal => proposal.origin?.kind === 'run_review_set';
export interface ReviewOpenTarget { readonly path?: string; readonly location_id?: string; readonly digest?: string; readonly revision?: number }
export interface ReviewDiffLine {
  readonly kind: 'context' | 'added' | 'removed' | 'hunk' | 'note'; readonly text: string;
  readonly old_line?: number; readonly new_line?: number;
}
export interface ReviewFileDiff {
  readonly location_id?: string;
  readonly path: string; readonly binary: boolean; readonly added: number; readonly removed: number;
  readonly lines: readonly ReviewDiffLine[];
}
export type ReviewQuery = { readonly action: 'list'; readonly run_id?: string; readonly cursor?: string } |
  { readonly action: 'proposal' | 'recovery' | 'revert_recovery'; readonly proposal_id: string } |
  { readonly action: 'file'; readonly proposal_id: string; readonly path: string; readonly location_id?: string };
export interface ReviewReply {
  readonly recovery?: ReviewRecovery;
	readonly actions?: readonly ReviewActionReceipt[];
  readonly proposals?: readonly ReviewProposal[]; readonly proposal?: ReviewProposal;
  readonly diff?: ReviewFileDiff; readonly has_more: boolean; readonly next_cursor?: string;
}
export interface ReviewCommand {
  readonly command_id: string; readonly proposal_id: string; readonly revision: number;
  readonly digest: string; readonly action: 'approve' | 'request_changes' | 'reject' | 'open_editor' | 'reconcile' | 'repair_index' | 'revert' | 'reconcile_revert' | 'repair_revert'; readonly path?: string; readonly location_id?: string; readonly feedback?: string; readonly reason?: string;
}
export interface ReviewActionReceipt {
  readonly repository_results?: readonly ReviewRepositoryResult[];
  readonly feedback?: ReviewFeedbackReceipt;
  readonly task_id: string; readonly command_id: string; readonly proposal_id: string;
  readonly action: string; readonly state: string; readonly commit?: string; readonly error?: string;
}
export interface ReviewFeedbackReceipt {
  readonly work_origin_id: string; readonly operation_id: string; readonly receipt_id: string;
  readonly wake_sequence: number; readonly enrollment_sequence: number;
  readonly provider_operation_id?: string; readonly execution_state?: string;
  readonly execution_stage?: 'queued' | 'planned' | 'admission' | 'dispatch' | 'result';
  readonly execution_detail?: string; readonly execution_code?: string;
  readonly decision_id?: string; readonly outcome_receipt_id?: string;
}
export interface ReviewClient {
  reviewQuery(query: ReviewQuery): Promise<ReviewReply>;
  reviewCommand(command: ReviewCommand): Promise<ReviewActionReceipt>;
}
export interface ReviewRecovery {
  readonly repository_results?: readonly ReviewRepositoryResult[];
  readonly state: 'unresolved' | 'not_applied' | 'landed' | 'partially_landed' | 'index_repair_available' | 'reverted' | 'partially_reverted' | 'revert_repair_available';
  readonly reason: string; readonly commit?: string; readonly observed_head?: string;
}
export interface ReviewRepositoryResult {
  readonly location_id: string; readonly repository: string; readonly snapshot_digest: string;
  readonly state: 'pending' | 'running' | 'ref_pending' | 'completed' | 'failed' | 'interrupted' | 'not_applied' | 'landed' | 'index_repair_available' | 'unresolved' | 'reverted' | 'revert_repair_available';
  readonly commit?: string; readonly ref?: string; readonly index_applied: boolean; readonly working_applied: boolean;
  readonly original_commit?: string; readonly observed_head?: string; readonly reason?: string;
}
