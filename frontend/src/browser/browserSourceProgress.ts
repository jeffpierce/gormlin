import type { BrowserSourceProgress } from './browserClient';

/** Exactly what was observed: the read count, its total when observed, and the host of the latest source. */
export function sourceProgressText(progress: BrowserSourceProgress): string {
  const read = progress.sources_total === undefined
    ? `read ${progress.sources_read} ${progress.sources_read === 1 ? 'source' : 'sources'}`
    : `read ${progress.sources_read} of ${progress.sources_total} sources`;
  return progress.latest_host === undefined ? read : `${read} · latest ${progress.latest_host}`;
}
