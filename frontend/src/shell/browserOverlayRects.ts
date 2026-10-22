import type { StageOcclusion } from '../bridge/schemas';

const dialogSelector = '[role="dialog"], [role="alertdialog"], dialog[open]';
const overlaySelector = `[data-browser-overlay-rect], ${dialogSelector}`;
const modalSelector = '[data-modal-backdrop], [role="dialog"][aria-modal="true"], [role="alertdialog"][aria-modal="true"]';

function rendered(element: HTMLElement): boolean {
  if (element.getClientRects().length === 0) return false;
  const box = element.getBoundingClientRect();
  if (box.width <= 0 || box.height <= 0) return false;
  const style = getComputedStyle(element);
  return style.visibility !== 'hidden' && style.display !== 'none';
}

/** Shell-owned popup border boxes, never DOM from a loaded browser page. */
export function browserOverlayElements(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>(overlaySelector))
    .filter((element) => {
      const owner = element.closest('[data-browser-overlay]');
      if (owner instanceof HTMLDetailsElement && !owner.open) return false;
      // Dialog semantics supply coverage even when a portal did not opt into
      // the custom popup attributes. Its DOM remains below the native child.
      const dialog = element.matches(dialogSelector);
      return (dialog || owner !== null) && rendered(element);
    });
}

/** Modal coverage hides the native child; nonmodal panels clip its region. */
export function browserModalVisible(): boolean {
  return Array.from(document.querySelectorAll<HTMLElement>(modalSelector)).some(rendered);
}

// Native clipping follows the popup border box. CSS shadows remain mock styling;
// any part outside the clipped box may be obscured over native page pixels.
export function browserOverlayRects(stage: { left: number; top: number; width: number; height: number }): StageOcclusion[] {
  const rectangles: StageOcclusion[] = [];
  for (const element of browserOverlayElements()) {
    const box = element.getBoundingClientRect();
    const style = getComputedStyle(element);
    if (style.visibility === 'hidden' || style.display === 'none' || box.width <= 0 || box.height <= 0) continue;
    const left = box.left, top = box.top;
    const width = box.width, height = box.height;
    if (left + width <= stage.left || top + height <= stage.top
      || left >= stage.left + stage.width || top >= stage.top + stage.height) continue;
    const radius = Math.max(0, Number.parseFloat(style.borderTopLeftRadius) || 0);
    rectangles.push({ x: left, y: top, w: width, h: height, radius });
  }
  return rectangles;
}
