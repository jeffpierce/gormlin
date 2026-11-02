import { SchemaUsageHistory } from '../bridge/generated/usage.gen';
import type { UsageHistoryReply } from '../bridge/generated/usage.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

/** The spans the host serves; it refuses any other day count. */
export type UsageHistoryDays = 30 | 90;
export interface UsageHistoryClient { usageHistory(days: UsageHistoryDays): Promise<UsageHistoryReply> }

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so their shape is not re-validated here.
export function usageHistoryRequests(request: Request): UsageHistoryClient {
  return {
    async usageHistory(days) {
      const reply = (await request('query', SchemaUsageHistory, { days }, [SchemaUsageHistory], 30_000)) as UsageHistoryReply;
      if (reply.days !== days) throw new Error(`Usage history answered ${String(reply.days)} days, not the ${days} asked.`);
      return reply;
    },
  };
}
