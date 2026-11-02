import { parseAllowance } from '../bridge/allowanceWire';
import type { AccountAllowance } from './usageWire';

const malformed = (): never => { throw new Error('Malformed usage allowances.'); };

/** The usage summary's per-account allowance rows; a reply without the field lists none. */
export function parseAccountAllowances(value: unknown): readonly AccountAllowance[] {
  if (value === undefined) return [];
  if (!Array.isArray(value)) return malformed();
  return value.map((raw) => {
    const x = raw !== null && typeof raw === 'object' && !Array.isArray(raw) ? raw as Record<string, unknown> : malformed();
    if (typeof x.account_id !== 'string' || typeof x.account_label !== 'string' || typeof x.vendor_id !== 'string') return malformed();
    if (x.observed_at !== undefined && typeof x.observed_at !== 'string') return malformed();
    return { account_id: x.account_id, account_label: x.account_label, vendor_id: x.vendor_id, observed_at: x.observed_at, allowance: parseAllowance(x.allowance) };
  });
}
