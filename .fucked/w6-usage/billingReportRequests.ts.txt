import { Schema } from '../bridge/schemaNames';
import { parseBillingReportPage } from './billingRequests';
import type { BillingReportExpectation, BillingReportPageClient } from './billingWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

export function billingReportRequests(request: Request): BillingReportPageClient {
  const pending = new Map<string, Promise<ReturnType<typeof parseBillingReportPage>>>();
  return {
    async billingReportPage(payload, expected: BillingReportExpectation) {
      const limit = payload.limit ?? 50;
      if (!payload.report_id || payload.report_id.length > 128 || !Number.isSafeInteger(limit) || limit < 1 || limit > 100
        || !Number.isSafeInteger(expected.ordinal) || expected.ordinal < 0 || !Number.isSafeInteger(expected.row_count) || expected.row_count < 0
        || !expected.source_digest || expected.source_digest.length > 256
        || (payload.cursor !== undefined && (!payload.cursor || payload.cursor.length > 1024))) {
        throw new Error('Invalid retained billing report page request.');
      }
      const wire: Record<string, unknown> = { report_id: payload.report_id, limit };
      if (payload.cursor !== undefined) wire.cursor = payload.cursor;
      const key = JSON.stringify([payload.report_id, payload.cursor ?? '', limit, expected.source_digest, expected.row_count, expected.ordinal]);
      const prior = pending.get(key);
      if (prior) return prior;
      const work = request('query', Schema.BillingReport, wire, [Schema.BillingReport], 30_000)
        .then((reply) => parseBillingReportPage(reply, {
          id: payload.report_id, source_digest: expected.source_digest,
          row_count: expected.row_count, ordinal: expected.ordinal,
        }, limit))
        .finally(() => { if (pending.get(key) === work) pending.delete(key); });
      pending.set(key, work);
      return work;
    },
  };
}
