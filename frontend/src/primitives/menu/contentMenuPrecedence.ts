/*
 * Precedence between a row menu and the shell's content menu (the engine's
 * native menu with the app's Copy, Quote and Open items). The content menu
 * keeps every right-click it gives meaning to: a text field, a link, an image,
 * a code block, a chat message or saved result (data-context-menu-message-id),
 * a tool row (data-context-menu-tool-call-id), and any selected text the click
 * lands on. Everywhere else in a row the row menu opens. The list mirrors the
 * targets contextMenuSurface.ts classifies; a target added there is added here.
 */
const TEXT_FIELD = 'input:not([type="button"]):not([type="submit"]):not([type="reset"]):not([type="image"]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]):not([type="file"]), textarea, [contenteditable]:not([contenteditable="false"]), [role="textbox"]';
const CONTENT_TARGET = `${TEXT_FIELD}, a[href], img, pre, [data-context-menu-message-id], [data-context-menu-tool-call-id]`;

function elementOf(target: EventTarget | null): Element | null {
  if (typeof Element !== 'undefined' && target instanceof Element) return target;
  if (typeof Node !== 'undefined' && target instanceof Node) return target.parentElement;
  return null;
}

/** True when the shell's content menu owns a right-click (or Shift+F10) on this target, so the row menu stays shut. */
export function contentMenuOwns(target: EventTarget | null, selection: Selection | null = typeof window === 'undefined' ? null : window.getSelection()): boolean {
  const element = elementOf(target);
  if (element === null) return false;
  if (element.closest(CONTENT_TARGET) !== null) return true;
  return selection !== null && !selection.isCollapsed && selection.toString().trim() !== '' && selection.containsNode(element, true);
}
