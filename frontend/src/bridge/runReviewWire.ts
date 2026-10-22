import type { ConversationCoordinate, SurfaceEndpoint } from './conversationWire';
import type { RunArtifactSourceRef } from './runArtifactsWire';
import type { ReviewFile, RunSetReviewProposal } from './reviewWire';

export const RUN_REVIEW_CAPTURE = 'gormlin.review.run-capture.v1';
export interface RunReviewSetRef {
  readonly run_id: string; readonly snapshot_id: string; readonly source_set_id: string;
  readonly catalog_revision: number; readonly digest: string;
}
export interface RunReviewSourceReference extends RunArtifactSourceRef { readonly digest: string }
export interface WorkerReviewOrigin {
  readonly kind: 'worker_proposal';
  readonly worker_proposal: { readonly run_id: string; readonly task_id: string; readonly attempt_id: string; readonly standing_agent_id: string };
}
export interface RunSetReviewOrigin {
  readonly kind: 'run_review_set';
  readonly run_review_set: { readonly operator: SurfaceEndpoint; readonly parent: ConversationCoordinate; readonly source_set: RunReviewSetRef; readonly captured_at: string };
}
export interface ReviewRepositoryCapture {
  readonly location_id: string; readonly repository: string; readonly base_commit: string;
  readonly digest: string; readonly files: readonly ReviewFile[];
}
export interface RunReviewCaptureCommand { readonly command_id: string; readonly source_set: RunReviewSetRef }
export interface RunReviewCaptureReply { readonly command_id: string; readonly proposal: RunSetReviewProposal; readonly replayed: boolean }
export interface RunReviewClient { captureRunReview(command: RunReviewCaptureCommand): Promise<RunReviewCaptureReply> }
