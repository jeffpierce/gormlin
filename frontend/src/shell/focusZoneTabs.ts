import { getTabbableElements } from '../primitives/modal/focus';
import type { FocusZone } from './useFocusZones';

const ZONE_WORD: Record<FocusZone, string> = { topbar: 'Top bar', chat: 'Chat', stage: 'Stage' };

/**
 * Names a zone for the polite announcement. The stage names its mounted
 * surface from the selected stage tab, so the words read "Stage. Jobs.".
 */
export function zoneAnnouncement(zone: FocusZone): string {
  if (zone !== 'stage') return `${ZONE_WORD[zone]}.`;
  const surface = document.querySelector<HTMLElement>('[data-stage-tabs] [role="tab"][aria-selected="true"] .stage-tab__label')
    ?.textContent?.trim();
  return surface ? `Stage. ${surface}.` : 'Stage.';
}

/**
 * Tab and Shift+Tab wrap inside the zone root that holds focus: from the last
 * stop Tab returns to the first, and from the first Shift+Tab goes to the last.
 * F6 (handled by the caller) is the only key that crosses a zone boundary.
 */
export function wrapTabInRoot(event: KeyboardEvent, root: HTMLElement, isShown: (element: HTMLElement) => boolean): void {
  const active = document.activeElement;
  if (!(active instanceof HTMLElement)) return;
  const stops = getTabbableElements(root).filter(isShown);
  if (stops.length === 0) return;
  const first = stops[0];
  const last = stops[stops.length - 1];
  if (event.shiftKey && active === first) {
    event.preventDefault();
    last.focus({ preventScroll: true });
  } else if (!event.shiftKey && active === last) {
    event.preventDefault();
    first.focus({ preventScroll: true });
  }
}
