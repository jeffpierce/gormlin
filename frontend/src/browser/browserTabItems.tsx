import type { ReactNode } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAnswerState } from './useBrowserAnswer';
import { AnswerIcon } from './browserChromeIcons';
import { TabIcon } from './BrowserTabIcon';
import { SecureTabIcon } from './BrowserSecureStatusLine';

export interface BrowserTabItem {
  readonly id: string; readonly label: ReactNode; readonly ariaLabel: string; readonly icon: ReactNode; readonly width: number;
  readonly pinned?: boolean; readonly tone?: 'secure'; readonly onClose?: () => void;
  readonly onContextMenu?: (anchor: { readonly x: number; readonly y: number }) => void;
}

/** Page tabs followed by answer tabs, in the order the tab strip shows them. */
export function buildTabItems(
  state: BrowserViewState, answer: BrowserAnswerState | null | undefined,
  onAction: (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void,
  openTabMenu: (anchor: { readonly x: number; readonly y: number }, tabId: string) => void,
): BrowserTabItem[] {
  return [...state.tabs.map((tab) => ({
    id: `page:${tab.id}`, label: tab.secure ? <><span className="browser-chrome__secure-pill">Secure</span>{tab.title || 'New tab'}</> : tab.title || 'New tab',
    ariaLabel: `${tab.secure ? 'Secure tab: ' : ''}${tab.title || 'New tab'}${tab.loading ? ', loading' : ''}`,
    icon: tab.secure ? <SecureTabIcon /> : <TabIcon loading={tab.loading} faviconURL={tab.favicon_url} />,
    tone: tab.secure ? 'secure' as const : undefined,
    width: tab.pinned ? 44 : tab.id === state.active_tab_id ? 180 : 140, pinned: tab.pinned,
    onClose: tab.pinned ? undefined : () => onAction('close_tab', undefined, { tab_id: tab.id }),
    onContextMenu: (anchor: { readonly x: number; readonly y: number }) => openTabMenu(anchor, tab.id),
  })), ...(answer?.tabs.map((item) => ({
    id: `answer:${item.answerId}`, label: `Answer · ${item.state}`, ariaLabel: `Answer ${item.state}`,
    icon: <AnswerIcon />, width: 180, onClose: () => answer.onCloseAnswer(item.answerId),
  })) ?? [])];
}
