import { useEffect, type RefObject } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { browserHasFocus } from './browserFocus';
import { macKeyboard, primaryChord } from './browserChord';

/** Chrome's View page source chord: Ctrl+U, or Cmd+Option+U on macOS (by key position, since Option+U is a dead key). */
const viewSourceChord = (event: KeyboardEvent): boolean => event.code === 'KeyU' && !event.shiftKey &&
  (macKeyboard ? event.metaKey && event.altKey && !event.ctrlKey : event.ctrlKey && !event.altKey && !event.metaKey);

export interface BrowserChromeKeysInput {
  readonly state: BrowserViewState; readonly answer: BrowserAnswerState | null | undefined; readonly answerSelected: boolean;
  readonly navigationDisabled: boolean; readonly targetControlsDisabled: boolean; readonly inputRef: RefObject<HTMLInputElement | null>;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly onDraftChange: (value: string) => void; readonly beginInputEditing: () => void; readonly markEditing: (value: boolean) => void;
}

/**
 * Cmd+L (macOS) or Ctrl+L (elsewhere) focuses the address, +W closes the tab or answer, +T opens or reopens a tab,
 * +Shift+N opens a secure tab, while the browser surface has focus. The other key keeps its text-field meaning.
 * View page source opens the shown page's source in a new tab, a secure one for a secure page; with focus in the
 * page itself the host takes the same chord (cmd/gormlin/browser_context_tab.go).
 */
export function useBrowserChromeKeys({ state, answer, answerSelected, navigationDisabled, targetControlsDisabled, inputRef, onAction, onDraftChange, beginInputEditing, markEditing }: BrowserChromeKeysInput): void {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (browserHasFocus() && !event.defaultPrevented && viewSourceChord(event)) {
        const tab = state.tabs.find((candidate) => candidate.id === state.active_tab_id);
        const page = tab?.url ?? '';
        if (navigationDisabled || answerSelected || page === '' || /^view-source:/i.test(page)) return;
        event.preventDefault(); event.stopPropagation();
        onAction(tab?.secure === true ? 'new_secure_tab' : 'new_tab', `view-source:${page}`); return;
      }
      if (!browserHasFocus() || event.defaultPrevented || !primaryChord(event) || event.altKey) return;
      const key = event.key.toLowerCase();
      if (key === 'l') {
        event.preventDefault(); event.stopPropagation();
        beginInputEditing(); onDraftChange(state.url ?? ''); markEditing(true);
        requestAnimationFrame(() => { window.focus(); inputRef.current?.focus(); inputRef.current?.select(); }); return;
      }
      if (key === 'w' && !event.shiftKey) {
        if (answerSelected && answer) { event.preventDefault(); event.stopPropagation(); answer.onCloseAnswer(answer.activeAnswerId ?? answer.answerId); return; }
        if (!targetControlsDisabled && state.active_tab_id !== '') { event.preventDefault(); event.stopPropagation(); onAction('close_tab', undefined, { tab_id: state.active_tab_id }); }
        return;
      }
      if (navigationDisabled) return;
      if (key === 'n' && event.shiftKey) {
        event.preventDefault(); event.stopPropagation();
        if (answerSelected) answer?.onSelectAnswer('');
        onAction('new_secure_tab', 'about:blank'); return;
      }
      if (key === 't' && (!event.shiftKey || !targetControlsDisabled)) {
        event.preventDefault(); event.stopPropagation();
        if (answerSelected) answer?.onSelectAnswer('');
        onAction(event.shiftKey ? 'reopen_closed_tab' : 'new_tab', event.shiftKey ? undefined : 'about:blank');
      }
    };
    window.addEventListener('keydown', onKeyDown); return () => window.removeEventListener('keydown', onKeyDown);
  }, [answer, answerSelected, navigationDisabled, targetControlsDisabled, onAction, state.active_tab_id, state.tabs, state.url, onDraftChange]);
}
