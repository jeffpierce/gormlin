/** The host counts a valued-but-partial estimate in both valued_attempts and
 * unpriced_attempts. partial_attempts (absent from older hosts) separates them
 * so "unpriced" only ever counts attempts with no usable estimate. */
export function usagePartialCounts(row: { readonly unpriced_attempts: number; readonly partial_attempts?: number }): { partial: number; unpriced: number } {
  const partial = Math.max(0, Math.min(row.partial_attempts ?? 0, row.unpriced_attempts));
  return { partial, unpriced: row.unpriced_attempts - partial };
}

/** "3 requests: 1 counted in full, 1 in part, 1 not counted", each request once. */
export function countedSummary(row: { readonly attempt_count: number; readonly unpriced_attempts: number; readonly partial_attempts?: number; readonly estimated_attempts?: number }): string {
  const { partial, unpriced } = usagePartialCounts(row);
  const parts = [[row.attempt_count - partial - unpriced, 'counted in full'], [partial, 'counted in part'], [unpriced, 'not counted']] as const;
  const split = parts.filter(([n]) => n > 0).map(([n, word]) => `${n} ${word}`).join(', ');
  return [`${row.attempt_count} ${row.attempt_count === 1 ? 'request' : 'requests'}${partial + unpriced > 0 ? `: ${split}` : ''}`, estimatedNote(row)].filter(Boolean).join('; ');
}

/** "7 estimated by the host (provider reported no usage)", or "" when none.
 * An estimated attempt is priced from the host's own token measurement of the
 * request and the output it streamed, not from provider usage. */
export function estimatedNote(row: { readonly estimated_attempts?: number }): string {
  const n = row.estimated_attempts ?? 0;
  return n > 0 ? `${n} estimated from the host's token measurement (provider reported no usage)` : '';
}
