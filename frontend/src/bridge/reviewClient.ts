import { SchemaReviewCommand, SchemaReviewQuery } from './generated/review.gen';
import type { ReviewActionReceipt, ReviewCommand, ReviewQuery, ReviewReply } from './generated/review.gen';
import { whileReviewHistoryLoads } from './reviewLoading';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface ReviewClient {
  reviewQuery(query: ReviewQuery): Promise<ReviewReply>;
  reviewCommand(command: ReviewCommand): Promise<ReviewActionReceipt>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here.
export function reviewRequests(request: Request): ReviewClient {
  return {
    // A query made while the host is still reading the review history waits and asks again (reviewLoading.ts).
    async reviewQuery(query) { return (await whileReviewHistoryLoads(() => request('query', SchemaReviewQuery, { ...query }, [SchemaReviewQuery], 20_000), query.action)) as ReviewReply; },
    async reviewCommand(command) { return (await request('command', SchemaReviewCommand, { ...command }, [SchemaReviewCommand], 20_000)) as ReviewActionReceipt; },
  };
}
