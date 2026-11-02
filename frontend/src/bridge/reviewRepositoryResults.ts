import type { ReviewRepositoryResult } from './generated/review.gen';

const invalid = (): never => { throw new Error('The host returned invalid repository review outcomes.'); };
const text = (value: unknown): string => typeof value === 'string' && value.length > 0 ? value : invalid();
const optional = (row: Record<string, unknown>, key: string): Record<string, string> => row[key] === undefined ? {} : { [key]: text(row[key]) };
const states: readonly ReviewRepositoryResult['state'][] = ['pending', 'running', 'ref_pending', 'completed', 'failed', 'interrupted', 'not_applied', 'landed', 'index_repair_available', 'unresolved', 'reverted', 'revert_repair_available'];
const fields = ['location_id', 'repository', 'snapshot_digest', 'state', 'commit', 'ref', 'index_applied', 'working_applied', 'original_commit', 'observed_head', 'reason'];

/** One wire decoder is shared by host observations and the retained receipt codec. */
export function parseReviewRepositoryResults(value: unknown): readonly ReviewRepositoryResult[] {
  const rows = Array.isArray(value) ? value : invalid();
  const locations = new Set<string>();
  return rows.map((entry: unknown) => {
    if (typeof entry !== 'object' || entry === null || Array.isArray(entry)) invalid();
    const row = entry as Record<string, unknown>, location = text(row.location_id);
    if (Object.keys(row).some((key) => !fields.includes(key)) || locations.has(location)
      || !states.includes(row.state as ReviewRepositoryResult['state']) || typeof row.index_applied !== 'boolean' || typeof row.working_applied !== 'boolean') invalid();
    locations.add(location);
    return { location_id: location, repository: text(row.repository), snapshot_digest: text(row.snapshot_digest), state: row.state as ReviewRepositoryResult['state'],
      index_applied: row.index_applied as boolean, working_applied: row.working_applied as boolean,
      ...optional(row, 'commit'), ...optional(row, 'ref'), ...optional(row, 'original_commit'), ...optional(row, 'observed_head'), ...optional(row, 'reason') };
  });
}

export function validReviewRepositoryResults(value: unknown): value is readonly ReviewRepositoryResult[] {
  try { parseReviewRepositoryResults(value); return true; } catch { return false; }
}
