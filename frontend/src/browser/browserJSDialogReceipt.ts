import { pageHostClient } from '../bridge/client';

function report(event: string, fields: Record<string, string | boolean | number>): void {
  void pageHostClient().uiEvent({ level: 'debug', event, surface: 'browser', fields }).catch(() => undefined);
}

/**
 * Debug receipts (module ui.events) for a page dialog's keyboard path: who holds
 * DOM focus and whether this window has native focus when the dialog mounts, the
 * zone of the operator's last input and whether the dialog took focus, and which
 * key reached the document first. Role and key name only, never page content.
 */
export function watchDialogKeys(dialogId: string, kind: string, inside: (node: Element | null) => boolean,
  focusDecision: { readonly last_input: string; readonly took_focus: boolean }): () => void {
  report('browser.js_dialog.mounted', { dialog_id: dialogId, kind, window_focused: document.hasFocus(), focus_in_dialog: inside(document.activeElement), ...focusDecision });
  const onKey = (event: KeyboardEvent): void => {
    report('browser.js_dialog.first_key', { dialog_id: dialogId, kind, key: event.key, window_focused: document.hasFocus(), focus_in_dialog: inside(document.activeElement) });
    document.removeEventListener('keydown', onKey, true);
  };
  document.addEventListener('keydown', onKey, true);
  const sample = (when: string): void => report('browser.js_dialog.focus_sample', { dialog_id: dialogId, when, window_focused: document.hasFocus(), focus_in_dialog: inside(document.activeElement) });
  const timers = [400, 2000].map((ms) => window.setTimeout(() => sample(`${ms}ms`), ms));
  const onBlur = (): void => sample('window_blur'), onFocus = (): void => sample('window_focus');
  window.addEventListener('blur', onBlur); window.addEventListener('focus', onFocus);
  return () => {
    document.removeEventListener('keydown', onKey, true);
    timers.forEach((t) => window.clearTimeout(t));
    window.removeEventListener('blur', onBlur); window.removeEventListener('focus', onFocus);
  };
}
