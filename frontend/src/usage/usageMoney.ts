/** The one money format for every Usage figure. Amounts come from the host as decimal strings. */
const symbol = (currency: string | null | undefined): string => currency === 'USD' ? '$' : '';
const suffix = (currency: string | null | undefined): string => currency === 'USD' ? '' : ` ${currency || 'currency unavailable'}`;

/** 2 decimals from one unit up; 4 below it, so a fraction of a cent stays visible; "<$0.0001" under that. */
export function formatMoney(amount: string | number, currency: string | null | undefined): string {
  const value = Number(amount);
  if (!Number.isFinite(value)) return `${amount}${suffix(currency)}`;
  const abs = Math.abs(value);
  const digits = abs >= 1 || abs === 0 ? 2 : 4;
  const floor = 10 ** -digits;
  const body = abs > 0 && abs < floor / 2 ? `<${symbol(currency)}${floor.toFixed(digits)}`
    : `${value < 0 ? '-' : ''}${symbol(currency)}${abs.toLocaleString(undefined, { minimumFractionDigits: digits, maximumFractionDigits: digits })}`;
  return `${body}${suffix(currency)}`;
}

/** A y-axis tick: enough decimals that the four ticks of a small range stay distinct. */
export function formatMoneyTick(value: number, max: number, currency: string): string {
  const step = max / 4;
  const digits = step >= 1 ? 0 : Math.min(6, Math.ceil(-Math.log10(step)) + 1);
  return `${symbol(currency)}${value.toFixed(digits)}${suffix(currency)}`;
}
