import { SchemaBillingReport } from '../bridge/generated/usage.gen';
import type { BillingReportPage } from '../bridge/generated/usage.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

export interface BillingReportPageRequest { readonly report_id: string; readonly cursor?: string; readonly limit?: number }
/** What the caller already knows about the retained report, so a page that disagrees is refused. */
export interface BillingReportExpectation { readonly source_digest: string; readonly row_count: number; readonly ordinal: number }
export interface BillingReportPageClient { billingReportPage(payload: BillingReportPageRequest, expected: BillingReportExpectation): Promise<BillingReportPage> }

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen). The client only checks that a page continues
// the retained report the caller expected.
function checkPage(page: BillingReportPage, id: string, expected: BillingReportExpectation, limit: number): BillingReportPage {
  const header = page.report;
  if (header.id !== id || header.source_digest !== expected.source_digest || header.row_count !== expected.row_count) throw new Error('Billing report page does not belong to the expected retained report.');
  if (page.rows.length > limit) throw new Error('Billing report page returned more rows than requested.');
  page.rows.forEach((line, index) => {
    if (line.ordinal !== expected.ordinal + index || line.ordinal >= header.row_count) throw new Error(`Malformed billing report page.rows[${index}].ordinal.`);
  });
  const pageEnd = expected.ordinal + page.rows.length;
  if ((page.rows.length === 0 && page.next_cursor !== '') || (pageEnd < header.row_count && page.next_cursor === '') || (pageEnd >= header.row_count && page.next_cursor !== '')) {
    throw new Error('Billing report page cursor does not match its retained rows.');
  }
  return page;
}

export function billingReportRequests(request: Request): BillingReportPageClient {
  const pending = new Map<string, Promise<BillingReportPage>>();
  return {
    async billingReportPage(payload, expected) {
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
      const work = request('query', SchemaBillingReport, wire, [SchemaBillingReport], 30_000)
        .then((reply) => checkPage(reply as BillingReportPage, payload.report_id, expected, limit))
        .finally(() => { if (pending.get(key) === work) pending.delete(key); });
      pending.set(key, work);
      return work;
    },
  };
}
