import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/** The last cause reported for each Board read, so a source failing the same way on every push is logged once. */
const reported = new Map<string, string>();

/** A Board read failed. The screen keeps the last good data and the read repeats on its next push;
 * the failure goes to the diagnostics log once per source and cause, never onto the Board. */
export function reportBoardReadFailure(source: string, cause: string): void {
  if (reported.get(source) === cause) return;
  reported.set(source, cause);
  reportActiveUIEvent({ level: 'warn', event: 'board.read.failed', surface: 'board', cause, fields: { source } });
}

/** A Board read succeeded after a reported failure: logged once, and the next failure of that source is news again. */
export function reportBoardReadRecovered(source: string): void {
  if (!reported.delete(source)) return;
  reportActiveUIEvent({ level: 'info', event: 'board.read.recovered', surface: 'board', fields: { source } });
}

/** The message of a failed read, for its log line. */
export function readFailureCause(cause: unknown, fallback = 'unreadable'): string {
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) return cause.message;
  return fallback;
}
