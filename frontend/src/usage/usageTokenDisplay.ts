import type { UsageTotals } from '../bridge/generated/usage.gen';

type TokenCounter = 'input' | 'output' | 'total';

/** A scope's missing final input/output counters qualify only that subtotal. */
export function tokenLowerBound(totals: Pick<UsageTotals, 'token_coverage'>, counter: TokenCounter): boolean {
  const inputGap = (totals.token_coverage?.input_gap_attempts ?? 0) > 0;
  const outputGap = (totals.token_coverage?.output_gap_attempts ?? 0) > 0;
  return counter === 'input' ? inputGap : counter === 'output' ? outputGap : inputGap || outputGap;
}

export function tokenCount(value: number | null, lowerBound = false): string {
  if (value === null) return 'not reported';
  const count = value >= 1_000_000 ? `${(value / 1_000_000).toFixed(1)}M`
    : value >= 1_000 ? `${(value / 1_000).toFixed(1)}k` : String(value);
  return `${lowerBound ? '≥' : ''}${count}`;
}

export function tokenCountLabel(value: number | null, lowerBound = false): string {
  if (value === null) return 'not reported';
  return `${lowerBound ? 'at least ' : ''}${value.toLocaleString()}`;
}
