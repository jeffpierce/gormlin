/** The period a ceiling window spans, as a word: 'hour', 'day', 'week', 'month', or hours. Undefined for a window that is not a whole period. */
export function windowPeriodLabel(startIso: string, endIso: string): string | undefined {
  const start = Date.parse(startIso); const end = Date.parse(endIso);
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return undefined;
  const hours = (end - start) / 3_600_000;
  if (Math.abs(hours - 1) < 0.05) return 'hour';
  if (Math.abs(hours - 24) < 1) return 'day';
  if (Math.abs(hours - 168) < 2) return 'week';
  if (Math.abs(hours - 720) < 24 || Math.abs(hours - 744) < 24) return 'month';
  return hours >= 1 ? `${Math.round(hours)}h` : undefined;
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

/** A value with its window's period after it, as in '$20.00 / week'. The value alone when the window is not a whole period. */
export function withPeriod(value: string, startIso: string, endIso: string): string {
  const period = windowPeriodLabel(startIso, endIso);
  return period ? `${value} / ${period}` : value;
}

/** The usage bar's fill class for a lane, from its billing class: the same colours the usage page uses. */
export const LANE_FILL: Readonly<Record<string, string>> = { local: 'is-local', subscription: 'is-subscription', 'metered-api': 'is-metered' };
