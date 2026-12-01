import type { ArtifactArchivePreview } from './artifactTypes';

/** The host stops counting tar entries here, so a total at or above it is "at least". */
const COUNT_CAP = 200000;

/**
 * What the archive card says about how much of the listing it shows. A listing the host cut
 * ("Showing 500 of 3,000 entries.") must never read as a complete "500 entries".
 */
export function archiveSummary(preview: ArtifactArchivePreview, shown: number = preview.entries.length): string {
  const total = Math.max(preview.total_entries, preview.entries.length);
  const count = `${total.toLocaleString('en-US')}${total >= COUNT_CAP ? '+' : ''}`;
  if (preview.truncated || shown < total) return `Showing ${Math.min(shown, total).toLocaleString('en-US')} of ${count} entries.`;
  return `${count} ${total === 1 ? 'entry' : 'entries'}`;
}
