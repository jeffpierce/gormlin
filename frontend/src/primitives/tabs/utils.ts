import type { ReactNode } from 'react';
import type { TabId, TabItem } from './types';

export const ACTIVE_TAB_WIDTH = 196;
export const INACTIVE_TAB_WIDTH = 130;
// ChatTabStrip still uses the shared legacy count calculation. The newer
// Tabs primitive uses getVisibleTabs below, but these exports remain part of
// the primitive's public utility surface.
export const DEFAULT_VISIBLE_TAB_COUNT = 6;

export function firstEnabledTab(
  tabs: readonly TabItem[],
): TabItem | undefined {
  return tabs.find((tab) => !tab.disabled);
}

export function tabWidth(tab: TabItem, activeTabId: TabId | undefined): number {
  if (tab.width !== undefined && Number.isFinite(tab.width) && tab.width > 0) return tab.width;
  if (tab.pinned) return 44;
  return tab.id === activeTabId ? ACTIVE_TAB_WIDTH : INACTIVE_TAB_WIDTH;
}

export function domSafePart(value: string): string {
  return encodeURIComponent(value).replace(/[^a-zA-Z0-9_%-]/g, '-');
}

export function getVisibleCount(
  tabs: readonly TabItem[],
  width: number,
  activeTabId: TabId | undefined,
): number {
  if (tabs.length === 0) return 0;
  if (!Number.isFinite(width) || width <= 0) {
    return Math.min(DEFAULT_VISIBLE_TAB_COUNT, tabs.length);
  }
  const allTabsWidth = widthOf(tabs, activeTabId, 0);
  if (allTabsWidth <= width) return tabs.length;
  let usedWidth = 0;
  let visibleCount = 0;
  for (const tab of tabs) {
    const nextWidth = tabWidth(tab, activeTabId);
    if (visibleCount > 0 && usedWidth + nextWidth > width) break;
    usedWidth += nextWidth;
    visibleCount += 1;
  }
  return Math.max(1, Math.min(visibleCount, tabs.length));
}

function widthOf(tabs: readonly TabItem[], activeTabId: TabId | undefined, gap: number): number {
  return tabs.reduce((total, tab, index) => total + tabWidth(tab, activeTabId) + (index > 0 ? gap : 0), 0);
}

/** Keep the active tab, plus a manually focused tab when required, visible. */
export function getVisibleTabs(
  tabs: readonly TabItem[],
  wholeWidth: number,
  activeTabId: TabId | undefined,
  focusedTabId: TabId | undefined,
  gap = 0,
  overflowWidth = 66,
  preserveFocused = false,
): TabItem[] {
  if (tabs.length === 0) return [];
  if (widthOf(tabs, activeTabId, gap) <= wholeWidth) return [...tabs];
  const budget = Math.max(1, wholeWidth - overflowWidth - gap);
  const required = new Set<TabId>();
  if (activeTabId !== undefined) required.add(activeTabId);
  if (preserveFocused && focusedTabId !== undefined) required.add(focusedTabId);
  const requiredTabs = tabs.filter((tab) => required.has(tab.id));
  const selected = [...requiredTabs];
  // Fill the remaining budget from the entire ordered list. In particular,
  // an active first tab must still show the earliest later tabs that fit;
  // limiting candidates to the active tab's prefix strands spare space.
  for (const tab of tabs) {
    if (required.has(tab.id)) continue;
    const candidate = [...selected, tab].sort((a, b) => tabs.indexOf(a) - tabs.indexOf(b));
    if (widthOf(candidate, activeTabId, gap) <= budget) selected.push(tab);
  }
  return selected.sort((a, b) => tabs.indexOf(a) - tabs.indexOf(b));
}

export function tabLabel(tab: TabItem): ReactNode {
  return tab.label ?? tab.title ?? tab.id;
}

export function tabSlot(tab: TabItem): ReactNode {
  return tab.slot ?? tab.stateSlot;
}

export function joinClassNames(
  ...classNames: Array<string | undefined>
): string {
  return classNames.filter((className) => className !== undefined).join(' ');
}
