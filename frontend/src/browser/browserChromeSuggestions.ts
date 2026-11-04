import { navigateURL, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import type { BrowserControlAction } from './browserSchemas';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget } from './useBrowserAnswer';

export interface SuggestionInput {
  readonly typed: string; readonly mode: BrowserIntent; readonly state: BrowserViewState;
  readonly askEnabled: boolean; readonly askTargets: readonly BrowserAskTarget[];
  readonly matchingTargets: readonly BrowserAskTarget[]; readonly defaultAskTarget: BrowserAskTarget | undefined;
  readonly observedURL: string | undefined; readonly addressLike: boolean; readonly searchURLPrefix: string | null;
  readonly explicitCommand: string; readonly explicitSearch: string; readonly nativeLoading: boolean;
}

/** The one-field suggestion rows for what is typed: ask, navigate, search, then commands. */
export function buildSuggestions(input: SuggestionInput): readonly BrowserOneFieldSuggestion[] {
  const { typed, mode, state, askTargets, matchingTargets, defaultAskTarget, observedURL, addressLike, searchURLPrefix,
    explicitCommand, explicitSearch, nativeLoading } = input;
    const rows: BrowserOneFieldSuggestion[] = [];
    const forcedAsk = typed.startsWith('@');
    const forcedSearch = typed.startsWith('/');
    const forcedCommand = typed.startsWith('>') || (mode === 'command' && !forcedAsk && !forcedSearch);
    if (!forcedSearch && !forcedCommand && input.askEnabled) {
      const targets = forcedAsk ? matchingTargets : [...(defaultAskTarget ? [defaultAskTarget] : []), ...askTargets.filter((target) => target.conversationId !== defaultAskTarget?.conversationId)];
      if (observedURL && (!forcedAsk || targets.length === 1)) rows.push(...targets.slice(0, 3).map((target) => ({ id: `ask:${target.conversationId}`, label: `Ask ${target.label} about this page`, detail: observedURL,
        group: 'ASK' as const, kind: 'ask' as const, value: target.conversationId })));
      else if (forcedAsk || mode === 'ask') rows.push({ id: 'ask:unavailable', label: 'Choose an exact agent target', detail: !observedURL ? 'No observed page is available to ask about.' : targets.length > 1 ? 'More than one provided target matches this address.' : 'No provided target matches this address.',
        group: 'ASK', kind: 'unavailable', disabled: true });
    }
    if (forcedAsk) return rows;
    const needle = forcedSearch ? explicitSearch : typed;
    if (!forcedSearch && !forcedCommand) {
      const nav = [...state.tabs.map((tab) => ({ id: `tab:${tab.id}`, label: tab.title || 'New tab', detail: tab.url,
        group: 'NAVIGATE' as const, kind: 'tab' as const, value: tab.url, tabId: tab.id })),
      ...state.bookmarks.map((entry) => ({ id: `bookmark:${entry.id}`, label: entry.title || entry.url, detail: entry.url,
        group: 'NAVIGATE' as const, kind: 'bookmark' as const, value: entry.url })),
      ...state.history.map((entry) => ({ id: `history:${entry.id}`, label: entry.title || entry.url, detail: entry.url,
        group: 'NAVIGATE' as const, kind: 'history' as const, value: entry.url }))];
      if (addressLike) { const target = navigateURL(typed, searchURLPrefix); if (target) rows.push({ id: `navigate:${typed}`, label: 'Navigate to entered address', detail: typed,
        group: 'NAVIGATE', kind: 'navigate', value: target }); }
      rows.push(...nav.filter((row) => `${row.label} ${row.detail}`.toLowerCase().includes(needle.toLowerCase())).slice(0, 5));
    }
    if (!forcedCommand && needle !== '' && searchURLPrefix) {
      let engine = 'configured engine';
      try { engine = new URL(searchURLPrefix).hostname; } catch { /* Config validation reports malformed prefixes at save time. */ }
      rows.push({ id: `search:${needle}`, label: `Search ${engine} for “${needle}”`, detail: 'Web search', group: 'SEARCH', kind: 'search', value: needle });
    }
    if (forcedSearch) return rows;
    const commands: [string, string, BrowserControlAction][] = nativeLoading ? [['Stop loading', 'stop loading', 'stop']] : [['Reload page', 'reload page', 'reload']];
    commands.push(['Go home', 'go home', 'home'], ['Open new tab', 'open new tab', 'new_tab'], ['New secure tab', 'new secure tab', 'new_secure_tab'], ['Reopen closed tab', 'reopen closed tab', 'reopen_closed_tab']);
    if (state.active_tab_id) commands.push([state.tabs.find((tab) => tab.id === state.active_tab_id)?.pinned ? 'Unpin current tab' : 'Pin current tab', 'pin current tab', 'set_tab_pinned']);
    rows.push(...commands.filter(([label, value]) => forcedCommand ? explicitCommand === '' || `${label} ${value}`.toLowerCase().includes(explicitCommand.toLowerCase()) : `${label} ${value}`.toLowerCase().includes(typed.toLowerCase())).map(([label, value, action]) => ({ id: `command:${value}`, label, detail: `browser:${action}${action === 'reopen_closed_tab' ? ' · Ctrl+Shift+T' : ''}`,
        group: 'COMMAND' as const, kind: 'command' as const, value })));
    return rows.slice(0, 12);
}
