import { SchemaRunReviewCapture } from './generated/review.gen';
import type { RunReviewCaptureCommand, RunReviewCaptureReply } from './generated/review.gen';
import type { ClientRequest } from './clientRequests';

export interface RunReviewClient { captureRunReview(command: RunReviewCaptureCommand): Promise<RunReviewCaptureReply> }

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function runReviewRequests(request: ClientRequest): RunReviewClient {
  return {
    async captureRunReview(command) {
      return (await request('command', SchemaRunReviewCapture, { ...command }, [SchemaRunReviewCapture], 30_000)) as RunReviewCaptureReply;
    },
  };
}
