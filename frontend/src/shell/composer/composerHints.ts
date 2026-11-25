import { isBrowserView } from '../../bridge/browserRuntime';
import type { FieldStructure } from './composerFieldTypes';

/** Words under the message box. Desktop Enter sends; on a touch phone Enter is a newline and the Send button sends. */
export const INTERRUPT_HINT_KEYBOARD = 'Enter queues; Ctrl or Cmd+Enter sends now and interrupts.';
export const INTERRUPT_HINT_TOUCH = 'Send queues the message; Send now delivers it at once and interrupts.';

const STRUCTURE_HINT_KEYBOARD = {
  list: 'In a list, Enter adds an item and Enter on an empty item ends the list; Ctrl or Cmd+Enter sends.',
  code: 'In a code block, Enter adds a line, and Enter three times at the end (or the Down arrow) leaves the block; Ctrl or Cmd+Enter sends.',
  quote: 'In a quote, Enter adds a line and Enter on an empty line leaves the quote; Ctrl or Cmd+Enter sends.',
  heading: 'In a heading, Enter starts a new paragraph below it; Ctrl or Cmd+Enter sends.',
} as const;

const STRUCTURE_HINT_TOUCH = {
  list: 'In a list, Enter adds an item and Enter on an empty item ends the list.',
  code: 'In a code block, Enter adds a line, and Enter three times at the end leaves the block.',
  quote: 'In a quote, Enter adds a line and Enter on an empty line leaves the quote.',
  heading: 'In a heading, Enter starts a new paragraph below it.',
} as const;

export function interruptHintFor(touch: boolean): string { return touch ? INTERRUPT_HINT_TOUCH : INTERRUPT_HINT_KEYBOARD; }

export function structureHintFor(structure: Exclude<FieldStructure, null>, touch: boolean): string {
  return (touch ? STRUCTURE_HINT_TOUCH : STRUCTURE_HINT_KEYBOARD)[structure];
}

/** True when this page is the phone/remote view on a touch screen (coarse primary pointer): there Enter must not send. */
export function touchEnterNow(): { touch: boolean; browserView: boolean; coarse: boolean | null } {
  const browserView = isBrowserView();
  const coarse = typeof matchMedia === 'function' ? matchMedia('(pointer: coarse)').matches : null;
  return { touch: browserView && coarse === true, browserView, coarse };
}
