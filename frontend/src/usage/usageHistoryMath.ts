import type { UsageHistoryDay } from '../bridge/generated/usage.gen';
import { formatMoney } from './usageMoney';
import { costGapText } from './costGapText';

/** Rounds a maximum up to 1, 2, 2.5, 5 or 10 times a power of ten so axis ticks read cleanly. */
export function niceMax(value: number): number {
  if (!(value > 0)) return 1;
  const exponent = Math.floor(Math.log10(value));
  const base = 10 ** exponent;
  for (const step of [1, 2, 2.5, 5, 10]) if (value <= step * base) return step * base;
  return 10 * base;
}

const compact = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 });
export const compactNumber = (value: number): string => compact.format(value);
export const fullNumber = (value: number): string => value.toLocaleString();

export const moneyText = (amount: number, currency: string): string => formatMoney(amount, currency);

/** The currency drawn by default: USD when any cost is in it, else the first listed. */
export const defaultCurrency = (currencies: readonly string[]): string => currencies.includes('USD') ? 'USD' : (currencies[0] ?? '');

export const dayCost = (day: UsageHistoryDay, currency: string): number | null => {
  const amount = day.cost[currency];
  if (amount !== undefined) return Number(amount);
  const coverage = day.cost_coverage[currency];
  if (coverage === 'empty' && day.coverage_complete) return 0;
  return null;
};
export const dayCostLabel = (day: UsageHistoryDay, currency: string): string => {
  const amount = day.cost[currency];
  if (amount === undefined) {
    const status = day.cost_coverage[currency];
    if (status === 'unpriced') return `Unpriced ${currency} evidence`;
    if (status === 'unknown') return 'Unknown-currency cost evidence';
    if (status === 'not_applicable') return 'No applicable published API cost';
    if (status === 'other_currency') return `Other currency; no ${currency} amount`;
    if (status === 'empty' && day.coverage_complete) return 'No cost';
    return 'Cost unknown';
  }
  const gap = dayGapText(day);
  return `${day.cost_coverage[currency] === 'complete' ? '' : 'at least '}${moneyText(Number(amount), currency)}${gap ? ` (${gap})` : ''}`;
};

/** What one day's cost leaves out, in words; '' when nothing. */
const dayGapText = (day: UsageHistoryDay): string => [costGapText(day.unpriced_reasons),
  day.unpriced_cost_requests > 0 ? `${fullNumber(day.unpriced_cost_requests)} ${day.unpriced_cost_requests === 1 ? 'request has' : 'requests have'} no known cost` : ''].filter(Boolean).join(', ');

/** The cost of the whole range in words: the amount, or at least the amount and what it leaves out. */
export function rangeCostText(points: readonly UsageHistoryDay[], currency: string): string {
  const total = totalsOf(points, currency);
  if (!total.costObserved) return ` No ${currency} cost is known in this range.`;
  if (total.costComplete) return ` Cost ${moneyText(total.cost, currency)}.`;
  const unpriced = points.reduce((n, p) => n + p.unpriced_cost_requests, 0);
  const missing = [costGapText([...new Set(points.flatMap((p) => p.unpriced_reasons ?? []))]),
    unpriced > 0 ? `${fullNumber(unpriced)} ${unpriced === 1 ? 'request has' : 'requests have'} no known cost` : ''].filter(Boolean).join(', ');
  return ` Cost at least ${moneyText(total.cost, currency)}${missing ? `. Missing: ${missing}` : ''}.`;
}

export interface HistoryTotals { readonly input: number; readonly output: number; readonly cost: number; readonly costComplete: boolean; readonly costObserved: boolean; readonly busiest: UsageHistoryDay | null }
export function totalsOf(points: readonly UsageHistoryDay[], currency: string): HistoryTotals {
  let input = 0; let output = 0; let cost = 0; let costComplete = true; let costObserved = false; let busiest: UsageHistoryDay | null = null;
  for (const day of points) {
    input += day.input_tokens; output += day.output_tokens; if (!day.coverage_complete) costComplete = false;
    const amount = dayCost(day, currency); if (amount !== null) cost += amount;
    const status = day.cost_coverage[currency];
    if (day.cost[currency] !== undefined) costObserved = true;
    if (status === 'partial' || status === 'unpriced' || status === 'unknown' || (amount === null && status === undefined && day.requests > 0)) costComplete = false;
    if (busiest === null || day.input_tokens + day.output_tokens > busiest.input_tokens + busiest.output_tokens) busiest = day;
  }
  if (!costObserved) costComplete = false;
  return { input, output, cost, costComplete, costObserved, busiest: points.some((d) => !d.coverage_complete || d.missing_input_requests || d.missing_output_requests) ? null : busiest !== null && busiest.input_tokens + busiest.output_tokens > 0 ? busiest : null };
}

export function chartSummary(points: readonly UsageHistoryDay[], currency: string): string {
  const total = totalsOf(points, currency);
  const range = points.length > 0 ? `${points[0].date} to ${points[points.length - 1].date}` : 'no days';
  const busiest = total.busiest ? ` Busiest day ${total.busiest.date} with ${fullNumber(total.busiest.input_tokens)} input and ${fullNumber(total.busiest.output_tokens)} output tokens.` : '';
  const cost = currency ? rangeCostText(points, currency) : ' No priced cost is recorded in this range.';
  const gaps = points.reduce((n, p) => n + p.missing_input_requests + p.missing_output_requests, 0);
  const coverage = gaps ? ` ${fullNumber(gaps)} token counters are missing.` : '';
  const evidence = points.some((p) => p.unknown_currency_cost_requests) ? ' Some requests have unknown-currency cost evidence.' : '';
  const notApplicable = points.reduce((n, p) => n + p.cost_not_applicable_requests, 0);
  const unreadable = points.some((p) => !p.coverage_complete) ? ' The scanned range has unreadable or unknown-date evidence.' : '';
  return `${range}: ${fullNumber(total.input)} observed input tokens and ${fullNumber(total.output)} observed output tokens.${coverage}${cost}${notApplicable ? ` ${notApplicable} local requests had no applicable published API cost.` : ''}${evidence}${unreadable}${busiest}`;
}
