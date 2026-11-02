import type { UsageHistoryDay } from '../bridge/generated/usage.gen';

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

export function moneyText(amount: number, currency: string): string {
  const digits = amount >= 100 ? 0 : 2;
  return `${amount.toLocaleString(undefined, { minimumFractionDigits: digits, maximumFractionDigits: digits })} ${currency}`;
}

/** The currency drawn by default: USD when any cost is in it, else the first listed. */
export const defaultCurrency = (currencies: readonly string[]): string => currencies.includes('USD') ? 'USD' : (currencies[0] ?? '');

export const dayCost = (day: UsageHistoryDay, currency: string): number => Number(day.cost[currency] ?? '0');

export interface HistoryTotals { readonly input: number; readonly output: number; readonly cost: number; readonly busiest: UsageHistoryDay | null }
export function totalsOf(points: readonly UsageHistoryDay[], currency: string): HistoryTotals {
  let input = 0; let output = 0; let cost = 0; let busiest: UsageHistoryDay | null = null;
  for (const day of points) {
    input += day.input_tokens; output += day.output_tokens; cost += dayCost(day, currency);
    if (busiest === null || day.input_tokens + day.output_tokens > busiest.input_tokens + busiest.output_tokens) busiest = day;
  }
  return { input, output, cost, busiest: busiest !== null && busiest.input_tokens + busiest.output_tokens > 0 ? busiest : null };
}

export function chartSummary(points: readonly UsageHistoryDay[], currency: string): string {
  const total = totalsOf(points, currency);
  const range = points.length > 0 ? `${points[0].date} to ${points[points.length - 1].date}` : 'no days';
  const busiest = total.busiest ? ` Busiest day ${total.busiest.date} with ${fullNumber(total.busiest.input_tokens)} input and ${fullNumber(total.busiest.output_tokens)} output tokens.` : '';
  const cost = currency ? ` Estimated cost ${moneyText(total.cost, currency)}.` : ' No estimated cost is recorded in this range.';
  return `${range}: ${fullNumber(total.input)} input tokens and ${fullNumber(total.output)} output tokens.${cost}${busiest}`;
}
