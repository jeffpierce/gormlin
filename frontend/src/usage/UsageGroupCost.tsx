import type { UsageGroupValuation, UsageWindowValuation } from '../bridge/generated/usage.gen';
import { estimatedNote, usagePartialCounts as counts } from './usagePartialCounts';
import { hasOllamaVendor, OLLAMA_RATE_PROVENANCE } from './usageOllamaProvenance';

export interface UsageCostSource {
  readonly valuation?: UsageWindowValuation;
  readonly reason?: string;
}

const money = (row: UsageGroupValuation): string => row.currency === 'USD' ? `$${row.valued_subtotal}`
  : `${row.valued_subtotal} ${row.currency || 'currency unavailable'}`;

function rowText(row: UsageGroupValuation): string {
  const suffix = row.kind === 'api_equivalent' ? ' API-equiv.' : '';
  if (row.valued_attempts === 0) return `unpriced (${row.unpriced_attempts})${suffix}`;
  if (row.coverage === 'complete') return `~${money(row)}${suffix}${row.estimated_attempts ? ` (${row.estimated_attempts} estimated)` : ''}`;
  const { partial, unpriced } = counts(row);
  return `~${money(row)}${suffix}${partial ? ` (${partial} partially priced)` : ''}${unpriced ? ` + ${unpriced} unpriced` : ''}${row.estimated_attempts ? ` (${row.estimated_attempts} estimated)` : ''}`;
}

function rowDetail(row: UsageGroupValuation): string {
  const kind = row.kind === 'api_equivalent' ? 'Subscription API-equivalent value (not subscription spend)' : 'Estimated API cost';
  const { partial, unpriced } = counts(row);
  const split = row.partial_attempts === undefined ? ''
    : ` ${partial} valued attempt(s) omit some price categories; ${unpriced} attempt(s) have no usable estimate.`;
  const reasons = row.unpriced_reasons?.length ? ` Unpriced because: ${row.unpriced_reasons.join(', ')}.` : '';
  const estimated = estimatedNote(row) ? ` ${estimatedNote(row)}.` : '';
  return `${kind}: ${row.valued_attempts} of ${row.attempt_count} attempt(s) valued, ${row.coverage} coverage.${split}${reasons}${estimated}`;
}

/** Cost cell for one usage group: the host's published-price estimate for
 * exactly that group, or the stated reason there is none. Never a bare unknown. */
export function UsageGroupCost({ dimension, id, source }: {
  readonly dimension: UsageGroupValuation['dimension']; readonly id: string; readonly source: UsageCostSource;
}) {
  const note = 'Published-price estimate from the retained price snapshot, not a provider charge.';
  if (!source.valuation) {
    const why = source.reason ? `Estimate unavailable: ${source.reason}.` : 'No published-price estimate was returned for this window.';
    return <span className="usageDashboard__unknown" title={why} aria-label={why}>estimate unavailable</span>;
  }
  if (source.valuation.groups === undefined) {
    const why = 'This host values usage per model only; per-row estimates need a newer host.';
    return <span className="usageDashboard__unknown" title={why} aria-label={why}>not valued per row</span>;
  }
  const rows = source.valuation.groups.filter((row) => row.dimension === dimension
    && (row.id === id || (dimension === 'provider' && (row.vendor_ids.includes(id)
      || (hasOllamaVendor(row.vendor_ids) && ['ollama', 'vendor-ollama'].includes(id.toLowerCase()))))));
  if (rows.length === 0) {
    const local = dimension === 'lane' && id === 'local';
    const why = local ? 'Local models have no published price.'
      : 'No metered-API or subscription attempts in this row. Local and no-effect attempts carry no published-price estimate.';
    return <span className="usageDashboard__unknown" title={why} aria-label={why}>{local ? 'no price (local)' : 'not priced'}</span>;
  }
  const ollamaSpend = rows.some((row) => row.kind === 'estimated_api_cost' && hasOllamaVendor(row.rate_vendor_ids));
  const provenance = ollamaSpend ? ` ${OLLAMA_RATE_PROVENANCE}.` : '';
  const detail = `${rows.map(rowDetail).join(' ')} ${note}${provenance}`;
  return <span title={detail} aria-label={`${rows.map(rowText).join('; ')}. ${detail}`}>
    {rows.map(rowText).join(' · ')}
    {ollamaSpend && <small className="usageDashboard__costProvenance">{OLLAMA_RATE_PROVENANCE}</small>}
  </span>;
}
