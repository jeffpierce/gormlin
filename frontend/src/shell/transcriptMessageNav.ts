import type { KeyboardEvent } from 'react';

/*
 * Arrow-key navigation between a transcript's messages: Down/Up move focus to
 * the next/previous message (clamped at the ends), Home/End to the first/last.
 * It acts only from a focused message or a non-editing control inside one, so
 * arrows still scroll code blocks and move carets in fields.
 */
const OWN_ARROWS = 'input, textarea, select, pre, [contenteditable="true"], [role="textbox"]';

export function onMessageNavKeyDown(event: KeyboardEvent<HTMLElement>): void {
  if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
  const target = event.target as HTMLElement;
  const current = target.closest<HTMLElement>('[data-msg-item]');
  if (!current || target.closest(OWN_ARROWS)) return;
  const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[data-msg-item]'));
  const index = items.indexOf(current);
  const next = event.key === 'Home' ? items[0] : event.key === 'End' ? items[items.length - 1]
    : items[Math.min(items.length - 1, Math.max(0, index + (event.key === 'ArrowDown' ? 1 : -1)))];
  event.preventDefault();
  next.focus();
}
