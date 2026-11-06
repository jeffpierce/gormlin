import type { CSSProperties } from 'react';

/** Style that lifts a composer chip's menu so its bottom edge sits above the message field, not on it. The menus are
 * anchored to a chip in the row under the field; without this they cover the text being written. */
export function menuAboveField(anchor: HTMLElement | null): CSSProperties | undefined {
  const field = anchor?.closest('.gormlinComposer')?.querySelector('.gormlinComposer__field');
  if (!anchor || !field) return undefined;
  const lift = anchor.getBoundingClientRect().top - field.getBoundingClientRect().top;
  return lift > 0 ? { bottom: `calc(100% + ${Math.round(lift)}px + var(--space-xs))` } : undefined;
}
