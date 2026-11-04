/** The host counts a valued-but-partial estimate in both valued_attempts and
 * unpriced_attempts. partial_attempts (absent from older hosts) separates them
 * so "unpriced" only ever counts attempts with no usable estimate. */
export function usagePartialCounts(row: { readonly unpriced_attempts: number; readonly partial_attempts?: number }): { partial: number; unpriced: number } {
  const partial = Math.max(0, Math.min(row.partial_attempts ?? 0, row.unpriced_attempts));
  return { partial, unpriced: row.unpriced_attempts - partial };
}

/** Short form for a cost card: "3 partially priced, 2 unpriced", or "" when
 * every attempt has a complete estimate. */
export function unpricedShort(row: { readonly unpriced_attempts: number; readonly partial_attempts?: number; readonly estimated_attempts?: number }): string {
  const { partial, unpriced } = usagePartialCounts(row);
  return [partial ? `${partial} partially priced` : '', unpriced ? `${unpriced} unpriced` : '', estimatedNote(row)].filter(Boolean).join(', ');
}

/** "2 unpriced, 3 partially priced attempt(s)" or "2 unpriced attempt(s)". */
export function unpricedSummary(row: { readonly unpriced_attempts: number; readonly partial_attempts?: number; readonly estimated_attempts?: number }): string {
  const { partial, unpriced } = usagePartialCounts(row);
  const base = partial ? `${unpriced} unpriced, ${partial} partially priced attempt(s)` : `${unpriced} unpriced attempt(s)`;
  return estimatedNote(row) ? `${base}, ${estimatedNote(row)}` : base;
}

/** "7 estimated by the host (provider reported no usage)", or "" when none.
 * An estimated attempt is priced from the host's own token measurement of the
 * request and the output it streamed, not from provider usage. */
export function estimatedNote(row: { readonly estimated_attempts?: number }): string {
  const n = row.estimated_attempts ?? 0;
  return n > 0 ? `${n} estimated from the host's token measurement (provider reported no usage)` : '';
}
