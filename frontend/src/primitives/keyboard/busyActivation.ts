import { useEffect } from 'react';
import { reportActiveUIEvent } from '../../diagnostic/uiEvent';
import './busy.css';

/**
 * Loading states: a control whose action is in progress stays focusable,
 * ignores activation, and says so with aria-busy. Give it these props instead
 * of `disabled`, which would drop it from the tab order and lose the keyboard
 * of whoever was on it. Keep `disabled` for a control that cannot act at all.
 */
export function busyControlProps(busy: boolean): { readonly 'aria-busy'?: boolean; readonly 'aria-disabled'?: boolean } {
  return busy ? { 'aria-busy': true, 'aria-disabled': true } : {};
}

/** Elements whose activation (a click, or Enter or Space on them) runs an action. */
const ACTIVATABLE = [
  'button', 'summary', 'a[href]', 'input[type="button"]', 'input[type="submit"]', 'input[type="reset"]',
  'input[type="checkbox"]', 'input[type="radio"]', '[role="button"]', '[role="menuitem"]', '[role="menuitemradio"]',
  '[role="menuitemcheckbox"]', '[role="tab"]', '[role="switch"]', '[role="option"]', '[role="checkbox"]', '[role="radio"]',
].join(',');

function busyControl(target: EventTarget | null): HTMLElement | null {
  if (!(target instanceof Element)) return null;
  const control = target.closest<HTMLElement>(ACTIVATABLE);
  return control !== null && control.getAttribute('aria-busy') === 'true' ? control : null;
}

function ignoreBusyActivation(event: Event): void {
  if (event instanceof KeyboardEvent && event.key !== 'Enter' && event.key !== ' ') return;
  const control = busyControl(event.target);
  if (control === null) return;
  // Stopped at the document, before the page's own handlers (React's root listener) see it.
  event.preventDefault();
  event.stopPropagation();
  if (event instanceof KeyboardEvent && event.repeat) return;
  reportActiveUIEvent({ level: 'debug', event: 'control.busy.activation_ignored', surface: 'shell', fields: {
    trigger: event.type, key: event instanceof KeyboardEvent ? event.key : '', tag: control.tagName.toLowerCase(),
    role: control.getAttribute('role') ?? '', test_id: control.dataset.testid ?? '' } });
}

let installs = 0;

/** Installs the one document-level rule that busy controls ignore activation. Mount once, in the shell. */
export function useBusyActivationGuard(): void {
  useEffect(() => {
    if (typeof document === 'undefined') return undefined;
    if (installs === 0) {
      document.addEventListener('click', ignoreBusyActivation, true);
      document.addEventListener('keydown', ignoreBusyActivation, true);
    }
    installs += 1;
    return () => {
      installs -= 1;
      if (installs > 0) return;
      document.removeEventListener('click', ignoreBusyActivation, true);
      document.removeEventListener('keydown', ignoreBusyActivation, true);
    };
  }, []);
}
