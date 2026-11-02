/**
 * The subscription allowance a provider reported on a response: the 5-hour and
 * weekly windows and the paid-overage pool. A missing part is "not reported",
 * never zero (an overage-claimed response carries no window family at all).
 */
export interface AllowanceWindow { readonly utilization: number; readonly status?: string; readonly resets_at?: string }
export interface AllowanceOverage { readonly utilization: number; readonly status?: string; readonly in_use?: boolean }
export interface Allowance {
  readonly five_hour?: AllowanceWindow;
  readonly seven_day?: AllowanceWindow;
  readonly overage?: AllowanceOverage;
  readonly representative_claim?: string;
  readonly overage_billed?: boolean;
  readonly suspected_overage?: boolean;
}

const malformed = (): never => { throw new Error('The host returned a subscription allowance Gormlin cannot read.'); };
const record = (value: unknown): Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : malformed();
const fraction = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : malformed();
const optionalText = (value: unknown): string | undefined => value === undefined ? undefined : typeof value === 'string' && value.length <= 128 ? value : malformed();
const flag = (value: unknown): boolean | undefined => value === undefined ? undefined : typeof value === 'boolean' ? value : malformed();

function parseWindow(value: unknown): AllowanceWindow | undefined {
  if (value === undefined) return undefined;
  const x = record(value);
  const resets = optionalText(x.resets_at);
  if (resets !== undefined && !Number.isFinite(Date.parse(resets))) malformed();
  return { utilization: fraction(x.utilization), status: optionalText(x.status), resets_at: resets };
}

export function parseAllowance(value: unknown): Allowance | undefined {
  if (value === undefined) return undefined;
  const x = record(value);
  const overage = x.overage === undefined ? undefined : record(x.overage);
  return {
    five_hour: parseWindow(x.five_hour), seven_day: parseWindow(x.seven_day),
    overage: overage && { utilization: fraction(overage.utilization), status: optionalText(overage.status), in_use: flag(overage.in_use) },
    representative_claim: optionalText(x.representative_claim), overage_billed: flag(x.overage_billed), suspected_overage: flag(x.suspected_overage),
  };
}
