import type { UsageTotals } from './usageWire';

export function parseUsageTokenCoverage(value: unknown, label: string): UsageTotals['token_coverage'] {
  if (value === undefined) return undefined;
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed usage ${label}.`);
  const row = value as Record<string, unknown>;
  const count = (field: string): number => {
    const result = row[field];
    if (!Number.isSafeInteger(result) || (result as number) < 0) throw new Error(`Malformed usage ${label}.${field}.`);
    return result as number;
  };
  return { input_gap_attempts: count('input_gap_attempts'), output_gap_attempts: count('output_gap_attempts'), pending_attempts: count('pending_attempts') };
}
