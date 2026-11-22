import type { ReactElement } from 'react';
import type { BrowserControlAction, BrowserControlOptions } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { useBrowserPanels } from './useBrowserPanels';
import { BookmarkIcon } from './browserChromeIcons';
import { WebMCPSiteTools } from './WebMCPSiteTools';
import { BrowserDownloads } from './BrowserDownloads';
import { BrowserExtensions } from './BrowserExtensions';
import { BrowserCommandMenu } from './BrowserCommandMenu';

type Act = (action: BrowserControlAction, url?: string, options?: BrowserControlOptions) => void;

export interface BrowserToolbarActionsProps {
  readonly state: BrowserViewState; readonly navigationDisabled: boolean; readonly nativeLoading: boolean;
  readonly panels: ReturnType<typeof useBrowserPanels>;
  readonly onAction: Act; readonly onNavigate: Act;
}

/** The page tools after the address bar: bookmark star, site tools, downloads, extensions and the browser menu. */
export function BrowserToolbarActions({ state, navigationDisabled, nativeLoading, panels, onAction, onNavigate }: BrowserToolbarActionsProps): ReactElement {
  // The host reads the star from the whole bookmarks store; state.bookmarks holds only the newest ones.
  const bookmarked = state.tabs.find((tab) => tab.id === state.active_tab_id)?.bookmarked === true;
  const panel = (name: Parameters<typeof panels.show>[0]) => (next: boolean): void => (next ? panels.show(name) : panels.hide(name));
  return <>
    <button type="button" className="browser-chrome__icon-button target-size" aria-label={bookmarked ? 'Remove bookmark' : 'Bookmark current page'} aria-pressed={bookmarked}
      disabled={navigationDisabled || state.url === undefined || state.url === 'about:blank'}
      onClick={() => (bookmarked ? onAction('bookmark_remove', state.url) : onAction('bookmark_add'))}>
      <BookmarkIcon filled={bookmarked} />
    </button>
    <WebMCPSiteTools open={panels.open === 'site_tools'} onOpenChange={panel('site_tools')} />
    <BrowserDownloads downloads={state.downloads ?? []} open={panels.open === 'downloads'} disabled={navigationDisabled} onOpenChange={panel('downloads')} onAction={onAction} />
    <BrowserExtensions open={panels.open === 'extensions'} onOpenChange={panel('extensions')} onOpenTab={(url) => onNavigate('new_tab', url)} />
    <BrowserCommandMenu state={state} nativeLoading={nativeLoading} onBookmarks={() => panels.show('bookmarks')} onSitePermissions={() => panels.show('site_rules')} onNavigate={onNavigate} onAction={onAction} />
  </>;
}
