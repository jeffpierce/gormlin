import type { RefObject } from 'react';

const TABBABLE_SELECTOR = [
  'a[href]',
  'area[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  'iframe',
  'object',
  'embed',
  'audio[controls]',
  'video[controls]',
  'summary',
  '[contenteditable="true"]',
  '[tabindex]:not([tabindex="-1"])',
].join(',');

function isTabbable(element: HTMLElement): boolean {
  if (
    element.hasAttribute('hidden') ||
    element.getAttribute('aria-hidden') === 'true' ||
    element.matches(':disabled')
  ) {
    return false;
  }

  const tabIndex = element.getAttribute('tabindex');
  return tabIndex === null || Number(tabIndex) >= 0;
}

export function getTabbableElements(panel: HTMLElement): HTMLElement[] {
  return Array.from(panel.querySelectorAll<HTMLElement>(TABBABLE_SELECTOR)).filter(
    isTabbable,
  );
}

function canReceiveProgrammaticFocus(element: HTMLElement): boolean {
  if (
    element.hasAttribute('hidden') ||
    element.getAttribute('aria-hidden') === 'true' ||
    element.matches(':disabled')
  ) {
    return false;
  }

  return element.hasAttribute('tabindex') || element.tabIndex >= 0;
}

export function focusElement(element: HTMLElement): void {
  if (!element.isConnected) {
    return;
  }

  element.focus({ preventScroll: true });
}

export function focusInitialTarget(
  panel: HTMLDivElement,
  initialFocusRef: RefObject<HTMLElement | null> | undefined,
): void {
  const referencedTarget = initialFocusRef?.current;
  if (
    referencedTarget !== null &&
    referencedTarget !== undefined &&
    panel.contains(referencedTarget) &&
    canReceiveProgrammaticFocus(referencedTarget)
  ) {
    focusElement(referencedTarget);
    return;
  }

  const namedTarget = panel.querySelector<HTMLElement>(
    '[data-modal-initial-focus]',
  );
  if (namedTarget !== null && canReceiveProgrammaticFocus(namedTarget)) {
    focusElement(namedTarget);
    return;
  }

  const firstTabbable = getTabbableElements(panel)[0];
  focusElement(firstTabbable ?? panel);
}

export function restoreFocus(
  invoker: HTMLElement | null,
  fallback: HTMLElement | null,
): void {
  const returnTarget =
    invoker?.isConnected === true
      ? invoker
      : fallback?.isConnected === true
        ? fallback
        : null;

  if (returnTarget !== null) {
    focusElement(returnTarget);
    return;
  }

  // If the invoker is gone, the documented fallback is document.body. Make it
  // temporarily programmatically focusable because body is not focusable in
  // every browser by default, then restore its original tabindex attribute.
  const body = document.body;
  const previousTabIndex = body.getAttribute('tabindex');
  if (previousTabIndex === null) {
    body.setAttribute('tabindex', '-1');
  }
  focusElement(body);
  if (previousTabIndex === null) {
    body.removeAttribute('tabindex');
  }
}
