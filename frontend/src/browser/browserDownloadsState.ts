import type { BrowserControlEvent, BrowserDownload } from './browserClient';

/** The download, find and page-access fields of a control command, present only when given. */
export function chromeOptionsWire(options?: Pick<BrowserControlEvent, 'download_id' | 'query' | 'forward' | 'find_next' | 'origin' | 'permission'>): Pick<BrowserControlEvent, 'download_id' | 'query' | 'forward' | 'find_next' | 'origin' | 'permission'> {
  return {
    ...(options?.origin === undefined ? {} : { origin: options.origin }),
    ...(options?.permission === undefined ? {} : { permission: options.permission }),
    ...(options?.download_id === undefined ? {} : { download_id: options.download_id }),
    ...(options?.query === undefined ? {} : { query: options.query }),
    ...(options?.forward === undefined ? {} : { forward: options.forward }),
    ...(options?.find_next === undefined ? {} : { find_next: options.find_next }),
  };
}

export function formatBytes(bytes: number): string {
  if (bytes < 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let value = bytes / 1024; let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit += 1; }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${units[unit]}`;
}

/** Plain-words status for a row: progress while running, the outcome after. */
export function downloadStatus(d: BrowserDownload): string {
  switch (d.state) {
    case 'awaiting_save_as': return 'Choosing where to save';
    case 'in_progress': {
      const done = formatBytes(d.received_bytes);
      const progress = d.total_bytes > 0 ? `${done} of ${formatBytes(d.total_bytes)} (${Math.min(100, Math.floor((d.received_bytes / d.total_bytes) * 100))}%)` : done;
      return d.paused ? `Paused, ${progress}` : progress;
    }
    case 'complete': return `Done, ${formatBytes(d.received_bytes)}`;
    case 'cancelled': return 'Cancelled';
    case 'interrupted': return `Failed (code ${d.interrupt_reason}) after ${formatBytes(d.received_bytes)}`;
  }
}
