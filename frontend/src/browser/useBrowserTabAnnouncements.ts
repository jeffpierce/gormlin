import { useEffect, useRef } from 'react';
import { useAnnouncer } from '../shell/useAnnouncer';
import type { BrowserViewState } from './browserControl';

type Shown = ReadonlyMap<string, string>;

/**
 * Announces, politely, each browser tab and answer tab that opens or closes, from the host's state, so a tab opened
 * by a shortcut, a page or an agent is heard the same way as one opened from the strip. The first state seen, and
 * the first after the browser re-attaches, set the baseline and announce nothing.
 */
export function useBrowserTabAnnouncements(state: BrowserViewState, answerTabs: readonly { readonly answerId: string; readonly prompt: string }[]): void {
  const { announce } = useAnnouncer();
  const seen = useRef<{ readonly target: string; readonly pages: Shown; readonly answers: Shown } | null>(null);
  const target = `${state.target_id ?? ''}:${state.generation ?? ''}`;
  useEffect(() => {
    const pages: Shown = new Map(state.tabs.map((tab) => [tab.id, tab.title || 'New tab']));
    const answers: Shown = new Map(answerTabs.map((tab) => [tab.answerId, tab.prompt || 'Answer']));
    const previous = seen.current;
    seen.current = { target, pages, answers };
    if (previous === null || previous.target !== target || state.target_id === null) return;
    const opened = [...pages.keys()].filter((id) => !previous.pages.has(id));
    const closed = [...previous.pages.keys()].filter((id) => !pages.has(id));
    const answerOpened = [...answers.keys()].filter((id) => !previous.answers.has(id));
    const answerClosed = [...previous.answers.keys()].filter((id) => !answers.has(id));
    const lines = [
      ...opened.map((id) => `Tab opened: ${pages.get(id)}`), ...closed.map((id) => `Tab closed: ${previous.pages.get(id)}`),
      ...answerOpened.map(() => 'Answer tab opened'), ...answerClosed.map(() => 'Answer tab closed'),
    ];
    if (lines.length > 0) announce('polite', lines.join('. ') + '.');
  }, [announce, answerTabs, state.tabs, state.target_id, target]);
}
