import type { KeyboardEvent as ReactKeyboardEvent } from 'react';
import type { UISurface } from '../../bridge/uiEventClient';
import { reportActiveUIEvent } from '../../diagnostic/uiEvent';

/** Keys a text field's own handler acts on (send, submit, close, stop, move a highlight) and an input method also uses. */
const ACTION_KEYS = new Set(['Enter', 'Escape', 'Tab', 'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'PageUp', 'PageDown', 'Home', 'End']);

/** The last field and key reported: the same key left to the input method again, with no other key between, logs once. */
let lastHeld = '';

/**
 * True while the key belongs to an input method that is composing text (a Japanese, Chinese or Korean
 * candidate being chosen, accepted or cancelled). The field's own Enter, Esc, Tab and arrow handling must
 * then do nothing: Enter accepts the candidate and does not send, run or submit; Esc cancels the
 * composition and does not close, cancel or stop anything.
 *
 * Chromium on macOS delivers that key with its own name (key 'Enter', 'Escape'...) and isComposing set,
 * keyCode 229. On Windows and Linux the same key arrives named 'Process' with keyCode 229. Both are read
 * here, so every system answers the same way. Call it first in a handler, for every key.
 */
export function inputMethodOwnsKey(event: ReactKeyboardEvent<Element> | KeyboardEvent, field: string, surface: UISurface): boolean {
  const native = 'nativeEvent' in event ? event.nativeEvent : event;
  const composing = native.isComposing || native.keyCode === 229;
  const held = composing && ACTION_KEYS.has(native.key) ? `${field}:${native.key}` : '';
  if (held !== '' && held !== lastHeld) {
    reportActiveUIEvent({ level: 'debug', event: 'text_field.key.input_method', surface, fields: {
      field, key: native.key, decision: 'left_to_input_method', is_composing: native.isComposing, key_code: native.keyCode } });
  }
  lastHeld = held;
  return composing;
}
