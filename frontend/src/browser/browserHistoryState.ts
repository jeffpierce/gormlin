import type { BrowserHistoryStatus } from './browserClient';

export function historyStatusIsFresh(previous: BrowserHistoryStatus | null, next: BrowserHistoryStatus | null): boolean {
  return previous === null ? next !== null : next !== null && next.revision >= previous.revision;
}

export function historyFailureText(status: BrowserHistoryStatus | null, localError = ''): string {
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
