import { adminErrorText } from '../admin/adminErrorText';
import { pageHostClient } from '../bridge/client';

/**
 * Sends uncaught script errors and unhandled rejections to the host log as
 * shell.script_error, so a page that fails to render leaves a log line
 * instead of a blank window. Name and message only (the bridge scrubs and
 * bounds them); no stack or page body. At most MAX_REPORTS per page load,
 * then one shell.script_error_bound_reached line and silence. main.tsx imports
 * this module first so the listeners exist before the App graph evaluates.
 */
const MAX_REPORTS = 20;

{
  let reports = 0;
  const send = (kind: 'error' | 'rejection', reason: unknown, source: string, line: number, column: number): void => {
    reports += 1;
    if (reports > MAX_REPORTS + 1) return;
    const client = pageHostClient();
    if (reports === MAX_REPORTS + 1) {
      void client.uiEvent({ level: 'warn', event: 'shell.script_error_bound_reached', surface: 'shell',
        fields: { limit: MAX_REPORTS } }).catch(() => undefined);
      return;
    }
    const name = reason instanceof Error ? reason.name : typeof reason;
    const message = reason instanceof Error ? reason.message : adminErrorText(reason, String(reason));
    void client.uiEvent({ level: 'error', event: 'shell.script_error', surface: 'shell', cause: `${name}: ${message}`,
      fields: { kind, source: source.split('/').pop() ?? '', line, column } }).catch(() => undefined);
  };
  window.addEventListener('error', (event) => send('error', event.error ?? event.message, event.filename, event.lineno, event.colno));
  window.addEventListener('unhandledrejection', (event) => send('rejection', event.reason, '', 0, 0));
}
