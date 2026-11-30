import type { ReactNode } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { AnswerIcon, PinIcon } from './browserChromeIcons';
import { TabIcon } from './BrowserTabIcon';
import { SecureTabIcon } from './BrowserSecureStatusLine';

export interface BrowserTabItem {
  readonly id: string; readonly label: ReactNode; readonly ariaLabel: string; readonly icon: ReactNode; readonly width: number;
  readonly pinned?: boolean; readonly tone?: 'secure' | 'private'; readonly onClose?: () => void;
  readonly onContextMenu?: (anchor: { readonly x: number; readonly y: number }) => void;
}

/**
 * Where an answer stands, in a word for its tab; empty once it is answered or before its
 * conversation is loaded. The state is the ask's operation state (shell/composerTypes.ts),
 * or queued before the host accepted it and unavailable before its conversation loads.
 */
function answerStatus(state: string): string {
  switch (state) {
    case 'queued': case 'requested': case 'pending': return 'Working';
    case 'cancelling': return 'Stopping';
    case 'cancelled': return 'Stopped';
    case 'failed': return 'Failed';
    case 'held': return 'Waiting';
    case 'interrupted': return 'Interrupted';
    default: return '';
  }
}

/** Page tabs followed by answer tabs, in the order the tab strip shows them. */
export function buildTabItems(
  state: BrowserViewState, answer: BrowserAnswerState | null | undefined,
  onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void,
  openTabMenu: (anchor: { readonly x: number; readonly y: number }, tabId: string) => void,
): BrowserTabItem[] {
  const waiting = (tabId: string): boolean => (state.js_dialogs ?? []).some((d) => d.tab_id === tabId);
  return [...state.tabs.map((tab) => ({
    id: `page:${tab.id}`, label: tab.title || 'New tab',
    ariaLabel: `${tab.secure ? 'Secure tab: ' : tab.private ? 'Private tab: ' : ''}${tab.title || 'New tab'}${tab.loading ? ', loading' : ''}${waiting(tab.id) ? ', waiting on a page dialog' : ''}`,
    // The pin marker and the page-dialog count sit beside the icon, so a collapsed (pinned) tab keeps them.
    icon: <>{tab.secure ? <SecureTabIcon /> : <TabIcon loading={tab.loading} faviconURL={tab.favicon_url} />}
      {tab.pinned && <span className="browser-chrome__pin-mark" aria-hidden="true"><PinIcon /></span>}
      {waiting(tab.id) && <span className="browser-chrome__dialog-badge" aria-hidden="true">!</span>}</>,
    tone: tab.secure ? 'secure' as const : tab.private ? 'private' as const : undefined,
    width: tab.pinned ? 44 : Math.min(200, Math.max(100, 48 + 7 * (tab.title || 'New tab').length)), pinned: tab.pinned,
    // A pinned tab has no close button: the whole 44px tab stays the click target and Close tab is refused
    // until it is unpinned (BrowserTabMenu.tsx, cmd/gormlin/browsertabs.go).
    onClose: tab.pinned ? undefined : () => onAction('close_tab', undefined, { tab_id: tab.id }),
    onContextMenu: (anchor: { readonly x: number; readonly y: number }) => openTabMenu(anchor, tab.id),
  })), ...(answer?.tabs.map((item) => {
    const question = item.prompt || 'Answer';
    const status = answerStatus(item.state);
    return {
      id: `answer:${item.answerId}`, label: status ? `${status} · ${question}` : question, ariaLabel: `Answer: ${question}${status ? `, ${status.toLowerCase()}` : ''}`,
      icon: <AnswerIcon />, width: 180, onClose: () => answer.onCloseAnswer(item.answerId),
    };
  }) ?? [])];
}
