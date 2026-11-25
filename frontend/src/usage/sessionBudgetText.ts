import type { UsageSessionBudget, UsageSessionReplayCoverage } from '../bridge/generated/usage.gen';
import { fullNumber } from './usageHistoryMath';

export interface BudgetPresentation {
  readonly tokens: string;
  readonly percent: string;
  readonly standing: string;
  readonly evidence: string;
  readonly level: 'ok' | 'warn' | 'over' | 'unknown';
}

const displayTokens = (n: number): string => `${Number.isSafeInteger(n) ? '' : 'approximately '}${fullNumber(n)}`;

/** Shared by Usage and Admin. Numeric subtotals never imply complete coverage. */
export function sessionBudgetText(row: UsageSessionBudget, budget: number): BudgetPresentation {
  const known = row.observed_tokens != null || row.estimated_tokens != null;
  const complete = row.coverage === 'complete';
  const estimated = row.estimated_tokens != null;
  const partial = row.coverage === 'partial' || row.coverage === 'partial_estimated';
  const percent = known && budget > 0 ? row.percent : null;
  const observed = row.observed_tokens == null ? null : `${displayTokens(row.observed_tokens)} recorded`;
  const estimate = row.estimated_tokens == null ? null : `${displayTokens(row.estimated_tokens)} estimated`;
  const tokens = !known ? 'Usage unavailable' : [observed, estimate].filter(Boolean).join(' + ');
  let standing = budget <= 0 ? 'Budget off' : 'No usage recorded yet';
  let level: BudgetPresentation['level'] = 'unknown';
  if (percent != null && percent >= 80) {
    const threshold = percent >= 100 ? 100 : 80;
    const measuredCrossing = row.observed_tokens != null && row.observed_tokens / budget >= threshold / 100;
    standing = `${measuredCrossing ? partial || estimated ? 'Recorded subtotal reached' : 'Reached' : 'Estimated usage reached'} ${threshold}% threshold`;
    level = percent >= 100 ? 'over' : 'warn';
  } else if (budget > 0 && complete && percent != null) {
    standing = 'Within budget'; level = 'ok';
  } else if (budget > 0 && estimated && !partial && percent != null) {
    standing = 'Estimated below 80%; not measured';
  } else if (budget > 0 && percent != null) {
    standing = 'Below 80% of the usage recorded so far';
  }
  const gaps = [row.input_gap_requests > 0 ? `${fullNumber(row.input_gap_requests)} requests with missing or incomplete input` : '',
    row.output_gap_requests > 0 ? `${fullNumber(row.output_gap_requests)} requests with missing or incomplete output` : ''].filter(Boolean);
  const coverage = !known ? 'No usable input or output counters.'
    : partial ? 'Incomplete coverage; total consumption may be higher.'
      : estimated ? 'Includes host estimates, not a complete measured total.' : 'Complete measured coverage.';
  return {
    tokens, standing, level,
    percent: percent == null ? budget <= 0 ? 'Not applicable' : 'Unavailable'
      : `${!Number.isSafeInteger(percent) ? 'Approximately ' : estimated ? 'Estimated ' : partial ? 'At least ' : ''}${fullNumber(percent)}%${partial && estimated ? ' known subtotal' : ''}`,
    evidence: `${coverage} ${fullNumber(row.counted_requests)} counted requests.${gaps.length ? ` ${gaps.join('; ')}.` : ''}`,
  };
}

export function sessionReplayText(coverage: UsageSessionReplayCoverage): string {
  if (coverage.complete) return 'All recorded session history was loaded.';
  const reasons = [
    coverage.omitted_month_files > 0 ? `${fullNumber(coverage.omitted_month_files)} older month files omitted (newest ${coverage.replay_months} loaded)` : '',
    coverage.unreadable_files > 0 ? `${fullNumber(coverage.unreadable_files)} unreadable files` : '',
    coverage.unreadable_lines > 0 ? `${fullNumber(coverage.unreadable_lines)} unreadable or incomplete records` : '',
    coverage.listing_failed ? 'usage files could not be listed' : '',
    coverage.conversation_limit_reached ? 'the retained conversation limit was reached' : '',
  ].filter(Boolean);
  return `Session history is incomplete${reasons.length ? `: ${reasons.join('; ')}` : ''}. Missing conversations may have usage. This is separate from the graph's date range.`;
}
