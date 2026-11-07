/**
 * True while keyboard focus is inside the browser surface (the chrome or its panels), not the page.
 * A click on blank chrome (the empty tab-bar area) leaves focus on the document body; with the Browser
 * panel mounted that is still the browser's, so its chords must not be lost there.
 */
export function browserHasFocus(): boolean {
  const active = document.activeElement;
  if (active === null || active === document.body || active === document.documentElement) {
    return document.querySelector('.browser-surface, .stage__panel--browser') !== null;
  }
  return active instanceof Element && active.closest('.browser-surface, .stage__panel--browser') !== null;
}

export type ZoomChord = 'in' | 'out' | 'reset';

/** Ctrl/Cmd +, -, 0 as a zoom request; null for any other key event. */
export function zoomChord(event: KeyboardEvent): ZoomChord | null {
  if (!(event.ctrlKey || event.metaKey) || event.altKey || event.getModifierState('AltGraph') || event.isComposing) return null;
  if (event.key === '+' || event.key === '=' || event.code === 'Equal' || event.code === 'NumpadAdd') return 'in';
  if (event.key === '-' || event.key === '_' || event.code === 'Minus' || event.code === 'NumpadSubtract') return 'out';
  if (event.key === '0' || event.code === 'Numpad0') return 'reset';
  return null;
}
