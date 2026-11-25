import { useEffect, useRef } from 'react';
import type { BrowserViewState } from '../browser/browserControl';
import { consumeBrowserKeyboardReceipt } from '../browser/browserKeyboardState';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/** Host keyboard actions that run a shell command rather than a browser one. */
const SHELL_ACTIONS = new Set(['open_search']);

/**
 * Shell chords pressed while a web page holds the keyboard. The page leaves the
 * key unhandled, the host moves the keyboard to the shell and publishes a
 * forwarded receipt (cmd/gormlin/browserkeyboard_chrome.go); this runs the same
 * command the shell's own keyboard map runs for that chord. The command is the
 * shell's, not the page's, so it runs whatever page the receipt came from; a
 * receipt the host refused runs nothing.
 */
export function usePageShellShortcuts(state: BrowserViewState, openSearch: (() => void) | undefined): void {
  const latest = useRef(openSearch);
  latest.current = openSearch;
  const decided = useRef('');
  const logged = useRef('');
  const shortcut = state.keyboard_shortcut;
  useEffect(() => {
    if (!shortcut || !SHELL_ACTIONS.has(shortcut.action) || decided.current === shortcut.receipt_id) return;
    const fields = { receipt_id: shortcut.receipt_id, action: shortcut.action, key: shortcut.key, outcome: shortcut.outcome };
    const skip = shortcut.outcome !== 'forwarded' ? 'host_refused'
      : latest.current === undefined ? 'shell_keyboard_off'
        : !consumeBrowserKeyboardReceipt(shortcut.receipt_id) ? 'already_consumed' : '';
    decided.current = shortcut.receipt_id;
    if (skip !== '') {
      if (logged.current !== `${shortcut.receipt_id}:${skip}`) {
        logged.current = `${shortcut.receipt_id}:${skip}`;
        reportActiveUIEvent({ level: 'debug', event: 'shell.keyboard.page_chord', surface: 'shell',
          fields: { ...fields, decision: 'skipped', cause: skip, error_code: shortcut.error_code ?? '' } });
      }
      return;
    }
    window.focus();
    latest.current?.();
    reportActiveUIEvent({ level: 'debug', event: 'shell.keyboard.page_chord', surface: 'shell',
      fields: { ...fields, decision: 'opened_search', receipt_target_id: shortcut.target_id,
        receipt_generation: shortcut.generation, target_id: state.target_id, generation: state.generation } });
  }, [shortcut, state.generation, state.target_id]);
}
