const MAX_CAUSE = 240;
const bounded = (text: string): string => text.length > MAX_CAUSE ? `${text.slice(0, MAX_CAUSE)}…` : text;

/** The host cause carried by a bridge rejection: a string, or an object's own message/code. Never a body dump. */
function causeText(cause: unknown): string {
  if (typeof cause === 'string') return bounded(cause);
  if (cause instanceof Error) return bounded(cause.message);
  if (typeof cause === 'object' && cause !== null) {
    const row = cause as { readonly code?: unknown; readonly message?: unknown };
    if (typeof row.message === 'string' && row.message !== '') return bounded(row.message);
    if (typeof row.code === 'string' && row.code !== '') return bounded(row.code);
  }
  return '';
}

/**
 * Renders any rejection for a log line or notice. Bridge rejections are plain
 * BridgeFailure objects (bridge/clientTypes.ts), not Errors, so String(cause)
 * reads '[object Object]' and drops the host's reason. The result is
 * 'CODE: message (cause)' with each missing part omitted; a value with neither
 * code nor message names its shape (keys only, no values) rather than dumping it.
 */
export function bridgeFailureText(failure: unknown): string {
  if (typeof failure === 'string') return failure;
  if (failure === null || failure === undefined) return String(failure);
  if (typeof failure !== 'object') return String(failure);
  const row = failure as { readonly code?: unknown; readonly message?: unknown; readonly cause?: unknown };
  const code = typeof row.code === 'string' ? row.code : '';
  const message = typeof row.message === 'string' ? row.message : '';
  const detail = failure instanceof Error ? '' : causeText(row.cause);
  if (code === '' && message === '') {
    return failure instanceof Error ? failure.name : `unclassified ${Array.isArray(failure) ? 'array' : 'object'} rejection (keys: ${Object.keys(failure).slice(0, 8).join(',') || 'none'})`;
  }
  const head = code !== '' && message !== '' && message !== code && !message.startsWith(`${code}:`) ? `${code}: ${message}` : message || code;
  return detail !== '' && !head.includes(detail) ? `${head} (${detail})` : head;
}
