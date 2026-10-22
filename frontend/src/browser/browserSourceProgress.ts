import type { BrowserSourceProgressPayload } from '../bridge/schemas.browser';

/**
 * Source-read progress is read from the wire, never derived. The host publishes
 * the count it observed for one accepted operation against one target; this
 * module refuses a payload that does not carry that exact identity, so the
 * surface cannot show a count it cannot attribute.
 */
export function readBrowserSourceProgress(value: unknown): BrowserSourceProgressPayload | null {
  if (typeof value !== 'object' || value === null) return null;
  const row = value as Record<string, unknown>;
  const count = row.sources_read;
  if (typeof row.operation_id !== 'string' || row.operation_id === '' || typeof row.target_id !== 'string'
    || typeof row.generation !== 'number' || !Number.isInteger(row.generation)
    || typeof count !== 'number' || !Number.isInteger(count) || count < 0
    || typeof row.observed_at !== 'string') return null;
  const total = typeof row.sources_total === 'number' && Number.isInteger(row.sources_total) && row.sources_total >= count
    ? row.sources_total : undefined;
  return {
    operation_id: row.operation_id,
    ...(typeof row.standing_agent_id === 'string' ? { standing_agent_id: row.standing_agent_id } : {}),
    target_id: row.target_id, generation: row.generation, sources_read: count,
    ...(total === undefined ? {} : { sources_total: total }),
    ...(typeof row.latest_host === 'string' && row.latest_host !== '' ? { latest_host: row.latest_host } : {}),
    observed_at: row.observed_at,
  };
}

/** Exactly what was observed: the read count, its total when observed, and the host of the latest source. */
export function sourceProgressText(progress: BrowserSourceProgressPayload): string {
  const read = progress.sources_total === undefined
    ? `read ${progress.sources_read} ${progress.sources_read === 1 ? 'source' : 'sources'}`
    : `read ${progress.sources_read} of ${progress.sources_total} sources`;
  return progress.latest_host === undefined ? read : `${read} · latest ${progress.latest_host}`;
}
