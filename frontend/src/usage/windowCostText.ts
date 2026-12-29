import type { UsageSummaryView } from './usageClient';
import { formatMoney } from './usageMoney';
import { estimatedNote } from './usagePartialCounts';
import { costGapText, kindGaps } from './costGapText';

/** The estimated API cost of a usage reply's whole window (metered spend, then subscription API-equivalent value),
 * or why it has none. */
export function windowCostText(reply: UsageSummaryView): string {
  const valuation = reply.window_valuation;
  const parts = [valuation?.estimated_api_cost, valuation?.api_equivalent].flatMap((total, index) => {
    if (!total || total.valued_attempts === 0) return [];
    const kind = index === 1 ? ' API-equivalent (subscription)' : '';
    const amount = formatMoney(total.valued_subtotal, total.currency);
    const gap = total.unpriced_attempts > 0 ? costGapText(kindGaps(valuation, index === 1 ? 'api_equivalent' : 'estimated_api_cost')) : '';
    const notes = [gap, estimatedNote(total)].filter(Boolean).join('; ');
    return [`${total.unpriced_attempts > 0 ? 'at least ' : ''}${amount}${kind}${notes ? `; ${notes}` : ''}`];
  });
  if (parts.length > 0) return parts.join(' · ');
  return reply.window_valuation_reason ? `Estimate unavailable: ${reply.window_valuation_reason}` : 'No priced requests in this window';
}
