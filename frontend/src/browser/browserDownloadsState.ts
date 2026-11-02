/** One download of this run, as the host publishes it. total_bytes is -1 when unknown. */
export interface BrowserDownloadPayload {
  readonly id: number; readonly name: string; readonly path: string;
  readonly state: 'awaiting_save_as' | 'in_progress' | 'complete' | 'cancelled' | 'interrupted';
  readonly received_bytes: number; readonly total_bytes: number;
  readonly cancellable: boolean; readonly paused: boolean; readonly interrupt_reason: number;
}

/** The active tab's find-in-page result; active is the 1-based current match, 0 when none. */
export interface BrowserFindPayload { readonly query: string; readonly count: number; readonly active: number; readonly done: boolean }

/** The download and find fields of a control command, present only when given. */
export function chromeOptionsWire(options?: { readonly download_id?: number; readonly query?: string; readonly forward?: boolean; readonly find_next?: boolean; readonly origin?: string; readonly permission?: string }): Record<string, number | string | boolean> {
  const wire: Record<string, number | string | boolean> = {};
  if (options?.origin !== undefined) wire.origin = options.origin;
  if (options?.permission !== undefined) wire.permission = options.permission;
  if (options?.download_id !== undefined) wire.download_id = options.download_id;
  if (options?.query !== undefined) wire.query = options.query;
  if (options?.forward !== undefined) wire.forward = options.forward;
  if (options?.find_next !== undefined) wire.find_next = options.find_next;
  return wire;
}

const STATES = ['awaiting_save_as', 'in_progress', 'complete', 'cancelled', 'interrupted'];

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

export function readDownloads(value: unknown): BrowserDownloadPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(record).filter((d) => Number.isInteger(d.id) && typeof d.name === 'string' && STATES.includes(d.state as string)
    && typeof d.received_bytes === 'number' && typeof d.total_bytes === 'number' && typeof d.cancellable === 'boolean').map((d) => ({
    id: d.id as number, name: d.name as string, path: typeof d.path === 'string' ? d.path : '',
    state: d.state as BrowserDownloadPayload['state'], received_bytes: d.received_bytes as number, total_bytes: d.total_bytes as number,
    cancellable: d.cancellable as boolean, paused: d.paused === true, interrupt_reason: typeof d.interrupt_reason === 'number' ? d.interrupt_reason : 0,
  }));
}

export function readFind(value: unknown): BrowserFindPayload | null {
  if (!record(value) || typeof value.query !== 'string' || !Number.isInteger(value.count) || !Number.isInteger(value.active)
    || typeof value.done !== 'boolean') return null;
  return { query: value.query, count: value.count as number, active: value.active as number, done: value.done };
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
export function downloadStatus(d: BrowserDownloadPayload): string {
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
