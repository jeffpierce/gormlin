import type { BrowserHistoryEntryPayload, BrowserHistoryStatusPayload } from '../bridge/schemas';

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}
function integer(value: unknown): value is number { return typeof value === 'number' && Number.isInteger(value) && value >= 0; }

export function readHistory(value: unknown): BrowserHistoryEntryPayload[] {
  if (!Array.isArray(value)) return [];
  return value.filter(isRecord).filter((entry) => typeof entry.id === 'string' && typeof entry.url === 'string'
    && typeof entry.title === 'string' && typeof entry.observed_at === 'string')
    .map((entry) => ({ id: entry.id as string, url: entry.url as string, title: entry.title as string, observed_at: entry.observed_at as string }));
}

export function readHistoryStatus(value: unknown): BrowserHistoryStatusPayload | null {
  if (value === undefined || value === null) return null;
  if (!isRecord(value) || !integer(value.revision) || typeof value.loading !== 'boolean'
    || !['', 'history_read_failed'].includes(value.read_error as string)
    || !['', 'history_write_failed'].includes(value.write_error as string)
    || (value.last_loaded_at !== null && typeof value.last_loaded_at !== 'string')
    || typeof value.receipt_id !== 'string') return null;
  return { revision: value.revision, loading: value.loading,
    read_error: value.read_error as BrowserHistoryStatusPayload['read_error'],
    write_error: value.write_error as BrowserHistoryStatusPayload['write_error'],
    truncated: value.truncated === true,
    last_loaded_at: value.last_loaded_at as string | null, receipt_id: value.receipt_id };
}

export function historyStatusIsFresh(previous: BrowserHistoryStatusPayload | null, next: BrowserHistoryStatusPayload | null): boolean {
  return previous === null ? next !== null : next !== null && next.revision >= previous.revision;
}

export function historyFailureText(status: BrowserHistoryStatusPayload | null, localError = ''): string {
  const messages: string[] = [];
  if (status?.read_error === 'history_read_failed') messages.push('A history lookup failed — these results may be incomplete');
  if (status?.truncated === true) messages.push('Only the newest history page is shown; older history is stored but not listed');
  if (status?.write_error === 'history_write_failed') messages.push('New history could not be saved.');
  if (localError === 'history_retry_busy') messages.push('History is being saved. Retry in a moment.');
  else if (localError === 'history_retry_failed' && messages.length === 0) messages.push('History retry failed. Try again.');
  else if (localError === 'history_retry_failed') { /* The host's precise read/write failures are already visible. */ }
  else if (localError !== '') messages.push(localError);
  return messages.map((message, index) => index < messages.length - 1 && !/[.!?]$/.test(message) ? message + '.' : message).join(' ');
}

export function historyRetryError(code?: string, message?: string): string {
  if (code === 'history_retry_busy') return 'history_retry_busy';
  if (code === 'history_retry_failed') return 'history_retry_failed';
  return message || 'History retry failed.';
}
