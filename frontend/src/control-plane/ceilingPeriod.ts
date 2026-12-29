import { costGapText } from '../usage/costGapText';

/** How often a saved ceiling starts counting again: '' is once over its whole window. The host decides which period a moment falls in. */
export const CEILING_PERIODS: readonly { readonly value: string; readonly label: string }[] = [
  { value: '', label: 'Once, over the whole window' },
  { value: 'day', label: 'Every day' },
  { value: 'week', label: 'Every week' },
  { value: 'month', label: 'Every month' },
];

/** The word a recurring rule's figures are 'per', as in '600 / day'; undefined for a rule that does not repeat. */
export function periodLabel(period: string | undefined): string | undefined {
  return period === 'day' || period === 'week' || period === 'month' ? period : undefined;
}

/** How often a rule repeats, for a saved-rule line: 'every day', or 'once'. */
export function repeatsText(period: string | undefined): string {
  const label = periodLabel(period);
  return label ? `every ${label}` : 'once';
}

/** A wall-clock duration in hours and minutes, with zero units dropped: '4h', '1h 12m', '12m'. Seconds are not shown. */
export function durationText(milliseconds: number): string {
  const minutes = Math.floor(Math.max(0, milliseconds) / 60_000);
  const hours = Math.floor(minutes / 60);
  const remainder = minutes % 60;
  if (hours === 0) return `${remainder}m`;
  return remainder === 0 ? `${hours}h` : `${hours}h ${remainder}m`;
}

const CURRENCY_SYMBOLS: Readonly<Record<string, string>> = { USD: '$', EUR: '€', GBP: '£' };

/** A money amount with its currency symbol where the currency has one ('$20.00'); otherwise the amount and the currency code ('20.00 CHF'). Two decimals at least. */
export function moneyText(amount: string, currency: string): string {
  const shown = /^-?\d+(\.\d+)?$/.test(amount)
    ? (() => { const [whole, fraction = ''] = amount.split('.'); return `${whole}.${fraction.padEnd(2, '0')}`; })()
    : amount;
  const symbol = CURRENCY_SYMBOLS[currency.toUpperCase()];
  return symbol ? `${symbol}${shown}` : `${shown} ${currency}`;
}

/** A value with its rule's period after it, as in '$20.00 / week'. The value alone for a rule that does not repeat. */
export function withPeriod(value: string, period: string | undefined): string {
  const label = periodLabel(period);
  return label ? `${value} / ${label}` : value;
}

/** What a money measurement leaves out, in words; undefined when it is complete. Nothing left out is counted as free. */
export function missingCostText(summary: { readonly complete: boolean; readonly has_more: boolean; readonly unpriced_reasons?: readonly string[];
  readonly gaps: readonly { readonly reason: string }[] }): string | undefined {
  if (summary.complete) return undefined;
  const reasons = [costGapText(summary.unpriced_reasons), summary.gaps.some((gap) => gap.reason === 'possible_effect_attempt_open') ? 'a request is still running' : '',
    summary.has_more ? 'more requests are still to be checked' : ''].filter(Boolean);
  return reasons.join(', ') || 'some requests could not be measured';
}

/** Said on a money limit whose measurement leaves costs out and that is not reached. */
export const STILL_SENDS = 'Some costs are missing, so requests still go out until the known costs reach the limit.';

/** The usage bar's fill class for a lane, from its billing class: the same colours the usage page uses. */
export const LANE_FILL: Readonly<Record<string, string>> = { local: 'is-local', subscription: 'is-subscription', 'metered-api': 'is-metered' };
