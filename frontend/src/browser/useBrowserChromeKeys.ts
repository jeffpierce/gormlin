import { useEffect, type RefObject } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { browserHasFocus } from './browserFocus';
import { primaryChord } from './browserChord';

export interface BrowserChromeKeysInput {
  readonly state: BrowserViewState; readonly answer: BrowserAnswerState | null | undefined; readonly answerSelected: boolean;
  readonly navigationDisabled: boolean; readonly inputRef: RefObject<HTMLInputElement | null>;
  readonly onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;
  readonly onDraftChange: (value: string) => void; readonly beginInputEditing: () => void; readonly markEditing: (value: boolean) => void;
}

/**
 * Cmd+L (macOS) or Ctrl+L (elsewhere) focuses the address, +W closes the tab or answer, +T opens or reopens a tab,
 * +Shift+N opens a secure tab, while the browser surface has focus. The other key keeps its text-field meaning.
 */
export function useBrowserChromeKeys({ state, answer, answerSelected, navigationDisabled, inputRef, onAction, onDraftChange, beginInputEditing, markEditing }: BrowserChromeKeysInput): void {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!browserHasFocus() || event.defaultPrevented || !primaryChord(event) || event.altKey) return;
      const key = event.key.toLowerCase();
      if (key === 'l') {
        event.preventDefault(); event.stopPropagation();
        beginInputEditing(); onDraftChange(state.url ?? ''); markEditing(true);
        requestAnimationFrame(() => { window.focus(); inputRef.current?.focus(); inputRef.current?.select(); }); return;
      }
      if (key === 'w' && !event.shiftKey) {
        if (answerSelected && answer) { event.preventDefault(); event.stopPropagation(); answer.onCloseAnswer(answer.activeAnswerId ?? answer.answerId); return; }
        if (!navigationDisabled && state.active_tab_id !== '') { event.preventDefault(); event.stopPropagation(); onAction('close_tab', undefined, { tab_id: state.active_tab_id }); }
        return;
      }
      if (navigationDisabled) return;
      if (key === 'n' && event.shiftKey) {
        event.preventDefault(); event.stopPropagation();
        if (answerSelected) answer?.onSelectAnswer('');
        onAction('new_secure_tab', 'about:blank'); return;
      }
      if (key === 't') {
        event.preventDefault(); event.stopPropagation();
        if (answerSelected) answer?.onSelectAnswer('');
        onAction(event.shiftKey ? 'reopen_closed_tab' : 'new_tab', event.shiftKey ? undefined : 'about:blank');
      }
    };
    window.addEventListener('keydown', onKeyDown); return () => window.removeEventListener('keydown', onKeyDown);
  }, [answer, answerSelected, navigationDisabled, onAction, state.active_tab_id, state.url, onDraftChange]);
}
