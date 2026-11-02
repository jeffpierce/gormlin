import { SchemaSubscriptionChargeHistory, SchemaSubscriptionChargeRecord, SchemaSubscriptionPeriodCompare } from '../bridge/generated/usage.gen';
import type {
  SubscriptionChargeEvidence, SubscriptionChargeHistoryReply, SubscriptionChargeRecordRequest,
  SubscriptionPeriodCompareRequest, SubscriptionPeriodComparisonReply,
} from '../bridge/generated/usage.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

/** An exact configured account/vendor and half-open UTC billing period. */
export type SubscriptionPeriodScope = SubscriptionPeriodCompareRequest;

export interface SubscriptionComparisonClient {
  recordSubscriptionCharge(input: SubscriptionChargeRecordRequest): Promise<SubscriptionChargeEvidence>;
  subscriptionChargeHistory(scope: SubscriptionPeriodScope, cursor?: string): Promise<SubscriptionChargeHistoryReply>;
  compareSubscriptionPeriod(scope: SubscriptionPeriodScope): Promise<SubscriptionPeriodComparisonReply>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function subscriptionComparisonRequests(request: Request): SubscriptionComparisonClient {
  return {
    async recordSubscriptionCharge(input) {
      return (await request('command', SchemaSubscriptionChargeRecord, { ...input }, [SchemaSubscriptionChargeRecord], 15_000)) as SubscriptionChargeEvidence;
    },
    async subscriptionChargeHistory(scope, cursor = '') {
      const payload = { ...scope, limit: 25, ...(cursor ? { cursor } : {}) };
      return (await request('query', SchemaSubscriptionChargeHistory, payload, [SchemaSubscriptionChargeHistory], 15_000)) as SubscriptionChargeHistoryReply;
    },
    async compareSubscriptionPeriod(scope) {
      return (await request('query', SchemaSubscriptionPeriodCompare, { ...scope }, [SchemaSubscriptionPeriodCompare], 60_000)) as SubscriptionPeriodComparisonReply;
    },
  };
}
