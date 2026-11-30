/*
 * Render entry for the pinned browser tab close test: the page's real buildTabItems() drawn by the real Tabs
 * primitive (TabStrip), rendered to markup through react-dom/server (the test runner has no DOM).
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { buildTabItems, type BrowserTabItem } from '../../src/browser/browserTabItems';
import { TabStrip } from '../../src/primitives/tabs/TabStrip';
import type { BrowserViewState } from '../../src/browser/browserControl';
import type { TabId } from '../../src/primitives/tabs/types';

const page = (id: string, title: string, pinned: boolean) => ({ id, title, url: `https://${id}.test/`, loading: false,
  secure: false, private: false, pinned });

/** Two page tabs, the pinned one first, as the host reports them. */
function state(): BrowserViewState {
  return { tabs: [page('pinned', 'Pinned tab', true), page('plain', 'Plain tab', false)],
    active_tab_id: 'plain', js_dialogs: [] } as unknown as BrowserViewState;
}

/** The tab items the browser chrome renders, built by the product's own builder. */
export function items(): BrowserTabItem[] {
  return buildTabItems(state(), undefined, () => undefined, () => undefined);
}

/** The strip's markup for those items, active on the plain tab. */
export function renderTabs(): string {
  const tabRefs = { current: new Map<TabId, HTMLButtonElement>() };
  return renderToStaticMarkup(<TabStrip tabs={items()} idPrefix="test" activeTabId="page:plain"
    focusedTabId="page:plain" tabRefs={tabRefs} onActivate={() => undefined} onFocus={() => undefined}
    onKeyDown={() => undefined} />);
}
