import { useEffect, useRef } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import { consumeBrowserKeyboardReceipt } from './browserKeyboardState';
import { browserHasFocus, zoomChord } from './browserFocus';
import { macKeyboard, primaryChord } from './browserChord';

export interface BrowserShortcutHandlers {
  readonly openFind: () => void;
  readonly openDownloads: () => void;
  readonly openBookmarks: () => void;
  readonly showHistory: () => void;
}

export interface BrowserShortcutProps extends BrowserShortcutHandlers {
  readonly state: BrowserViewState;
  readonly navigationDisabled: boolean;
  readonly targetControlsDisabled: boolean;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
}

function typingTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement;
}

/**
 * Chrome's shortcuts while the browser chrome (not the page) has focus. The
 * page-focused path lives in cmd/gormlin/browserkeyboard.go; like it, chords
 * take Command on macOS and Control elsewhere (on macOS Control+Tab and
 * Control+PageUp/PageDown still switch tabs, as in Chrome). The listener is capture-phase so Ctrl+Tab beats the
 * address field's own Tab handling, and it acts only while focus is inside the
 * browser surface, so the chat composer never loses a key. On macOS
 * Option+Left/Right in a text field moves the caret by word, never the page.
 */
export function useBrowserShortcuts({ state, navigationDisabled, targetControlsDisabled, onAction, openFind, openDownloads, openBookmarks, showHistory }: BrowserShortcutProps): void {
  const latest = useRef({ state, navigationDisabled, targetControlsDisabled, onAction, openFind, openDownloads, openBookmarks, showHistory });
  latest.current = { state, navigationDisabled, targetControlsDisabled, onAction, openFind, openDownloads, openBookmarks, showHistory };
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent): void => {
      if (!browserHasFocus()) return;
      const { state: s, navigationDisabled: disabled, targetControlsDisabled, onAction: act } = latest.current;
      const key = event.key.toLowerCase();
      const commandKey = event.ctrlKey || event.metaKey;
      const tabSwitch = key === 'tab' || key === 'pagedown' || key === 'pageup';
      const primary = primaryChord(event) || (macKeyboard && tabSwitch && event.ctrlKey && !event.metaKey);
      const take = (): void => { event.preventDefault(); event.stopPropagation(); };
      // Zoom with focus in the chrome is the page's zoom. The host refuses it, with a typed cause, when it cannot apply.
      const zoom = zoomChord(event);
      if (zoom !== null) { take(); act(`page_zoom_${zoom}`); return; }
      const tabIds = s.tabs.map((tab) => tab.id);
      const at = tabIds.indexOf(s.active_tab_id);
      const select = (index: number): void => { if (!targetControlsDisabled && tabIds[index] !== undefined && tabIds[index] !== s.active_tab_id) act('switch_tab', undefined, { tab_id: tabIds[index] }); };
      if (!commandKey && event.altKey && !event.shiftKey && (key === 'arrowleft' || key === 'arrowright')) {
        if (macKeyboard && typingTarget(event.target)) return;
        take(); if (!disabled) act(key === 'arrowleft' ? 'back' : 'forward'); return;
      }
      if (!commandKey && !event.altKey && key === 'f5') { take(); if (!disabled) act(event.shiftKey ? 'reload_hard' : 'reload'); return; }
      if (!commandKey && !event.altKey && !event.shiftKey && key === 'escape') {
        // Esc in a field belongs to that field; elsewhere it stops a load.
        if (s.loading && !typingTarget(event.target) && !(event.target instanceof Element && event.target.closest('[data-browser-overlay]'))) { take(); act('stop'); }
        return;
      }
      if (!primary || event.altKey) return;
      if (key === 'f5') { take(); if (!disabled) act('reload_hard'); return; }
      if (tabSwitch) {
        if (key !== 'tab' && event.shiftKey) return; // Ctrl+Shift+PageUp/Down move the tab
        take();
        if (tabIds.length > 1 && at >= 0) select((at + (key === 'pageup' || (key === 'tab' && event.shiftKey) ? -1 : 1) + tabIds.length) % tabIds.length);
        return;
      }
      if (!event.shiftKey && /^[1-9]$/.test(key)) { take(); select(key === '9' ? tabIds.length - 1 : Number(key) - 1); return; }
      if (key === 'r') { take(); if (!disabled) act(event.shiftKey ? 'reload_hard' : 'reload'); return; }
      if (event.shiftKey) { if (key === 'o') { take(); latest.current.openBookmarks(); } return; }
      if (key === 'f') { take(); if (!targetControlsDisabled) latest.current.openFind(); return; }
      // As in Chrome, the bookmark key on a bookmarked page keeps the bookmark; only the lit star removes it.
      if (key === 'd') { take(); if (!targetControlsDisabled && s.url !== undefined && s.url !== 'about:blank') act('bookmark_add'); return; }
      if (key === 'h') { take(); latest.current.showHistory(); return; }
      if (key === 'j') { take(); latest.current.openDownloads(); }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, []);
}

/**
 * Keyboard receipts for shortcuts pressed while the page has focus. The host
 * performs page-affecting actions itself; these four only ask for a panel.
 */
export function useBrowserShortcutReceipts(state: BrowserViewState, handlers: BrowserShortcutHandlers): void {
  const shortcut = state.keyboard_shortcut;
  const latest = useRef(handlers);
  latest.current = handlers;
  useEffect(() => {
    if (!shortcut || shortcut.outcome !== 'forwarded' || shortcut.target_id !== state.target_id || shortcut.generation !== state.generation) return;
    if (shortcut.action !== 'open_find' && shortcut.action !== 'open_history' && shortcut.action !== 'open_downloads' && shortcut.action !== 'open_bookmarks') return;
    if (!consumeBrowserKeyboardReceipt(shortcut.receipt_id)) return;
    if (shortcut.action === 'open_find') latest.current.openFind();
    else if (shortcut.action === 'open_history') latest.current.showHistory();
    else if (shortcut.action === 'open_bookmarks') latest.current.openBookmarks();
    else latest.current.openDownloads();
  }, [shortcut?.receipt_id, shortcut?.action, shortcut?.outcome, shortcut?.target_id, shortcut?.generation, state.target_id, state.generation]);
}
