import { pageHostClient } from '../bridge/client';

/** What holds DOM focus, described by element role and label only: never a value or any page content. */
function focusHolder(): Record<string, string | boolean> {
  const el = document.activeElement;
  if (!el || el === document.body) return { holder: 'body', role: 'none', label: '', focus_visible: false };
  const html = el as HTMLElement;
  const label = el.getAttribute('aria-label') ?? (el instanceof HTMLButtonElement ? html.textContent ?? '' : '');
  return {
    holder: el.tagName.toLowerCase(), role: el.getAttribute('role') ?? (el instanceof HTMLButtonElement ? 'button' : el instanceof HTMLInputElement ? 'textbox' : 'none'),
    label: label.slice(0, 80), class_name: (html.className?.toString() ?? '').split(/\s+/)[0] ?? '',
    focus_visible: el.matches(':focus-visible'), in_browser_chrome: el.closest('.browser-chrome') !== null,
  };
}

/**
 * Debug receipt (module ui.events) naming which element holds focus right after an address-bar submit and again once
 * the navigation has settled, so an intermittent :focus-visible ring on Send can be explained from the log.
 * The host drops it unless ui.events (or ui, or all) is selected.
 */
export function reportFocusAfterSubmit(trigger: string): void {
  const client = pageHostClient();
  const send = (sample: string, delayMs: number): void => {
    window.setTimeout(() => {
      void client.uiEvent({ level: 'debug', event: 'browser.focus_after_submit', surface: 'browser',
        fields: { trigger, sample, delay_ms: delayMs, window_focused: document.hasFocus(), ...focusHolder() } }).catch(() => undefined);
    }, delayMs);
  };
  send('immediate', 0); send('settled', 750);
}
