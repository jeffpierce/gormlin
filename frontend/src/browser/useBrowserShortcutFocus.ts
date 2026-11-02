import { useEffect, useRef, type RefObject } from 'react';
import type { BrowserViewState } from './browserControl';
import { consumeBrowserKeyboardReceipt } from './browserKeyboardState';
import { requestNativeFocusExit } from '../shell/useFocusZones';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

/** Applies a forwarded native focus shortcut (address, chatbar, zone change) to the chrome's input. */
export function useBrowserShortcutFocus(
  state: BrowserViewState, draft: string, inputRef: RefObject<HTMLInputElement | null>,
  onDraftChange: (value: string) => void, markEditing: (value: boolean) => void,
): void {
  const pendingAddressReceipt = useRef('');
  useEffect(() => {
    const shortcut = state.keyboard_shortcut;
    if (!shortcut || shortcut.outcome !== 'forwarded'
      || !['focus_address', 'focus_chatbar', 'focus_zone_next', 'focus_zone_previous'].includes(shortcut.action)
      || shortcut.target_id !== state.target_id || shortcut.generation !== state.generation
      || !consumeBrowserKeyboardReceipt(shortcut.receipt_id)) return;
    if (shortcut.action === 'focus_zone_next' || shortcut.action === 'focus_zone_previous') {
      requestNativeFocusExit(shortcut.action === 'focus_zone_previous'); return;
    }
    if (shortcut.action === 'focus_chatbar') { window.focus(); inputRef.current?.focus(); return; }
    pendingAddressReceipt.current = shortcut.receipt_id;
    onDraftChange(state.url ?? ''); markEditing(true);
  }, [onDraftChange, state.generation, state.keyboard_shortcut?.receipt_id, state.target_id, state.url]);
  useEffect(() => {
    const receiptID = state.keyboard_shortcut?.receipt_id;
    if (receiptID === undefined || pendingAddressReceipt.current !== receiptID) return;
    const input = inputRef.current;
    if (input === null) return;
    const frame = requestAnimationFrame(() => {
      if (pendingAddressReceipt.current !== receiptID || inputRef.current !== input) return;
      window.focus(); input.focus(); input.select(); pendingAddressReceipt.current = '';
      recordDiagnosticMetadata('browser.keyboard.focus', { receipt_id: receiptID,
        target_id: state.target_id, generation: state.generation, requested: true,
        focused: document.activeElement === input, document_has_focus: document.hasFocus() });
    });
    return () => cancelAnimationFrame(frame);
  }, [draft, state.generation, state.keyboard_shortcut?.receipt_id, state.target_id]);
}
