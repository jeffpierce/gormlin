import type { UsageSummaryView } from './usageClient';
import { formatMoney } from './usageMoney';
import { estimatedNote, unpricedShort } from './usagePartialCounts';

/** The estimated API cost of a usage reply's whole window (metered spend, then subscription API-equivalent value),
 * or why it has none. */
export function windowCostText(reply: UsageSummaryView): string {
  const valuation = reply.window_valuation;
  const parts = [valuation?.estimated_api_cost, valuation?.api_equivalent].flatMap((total, index) => {
    if (!total || total.valued_attempts === 0) return [];
    const kind = index === 1 ? ' API-equivalent (subscription)' : '';
    const amount = formatMoney(total.valued_subtotal, total.currency);
    const notes = total.unpriced_attempts > 0 ? unpricedShort(total) : estimatedNote(total);
    return [`${amount}${kind}${total.unpriced_attempts > 0 ? ' valued subtotal' : ''}${notes ? `; ${notes}` : ''}`];
  });
  if (parts.length > 0) return parts.join(' · ');
  return reply.window_valuation_reason ? `Estimate unavailable: ${reply.window_valuation_reason}` : 'No priced requests in this window';
}
