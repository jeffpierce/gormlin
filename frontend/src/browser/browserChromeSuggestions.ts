import { navigateURL, type BrowserIntent, type BrowserOneFieldSuggestion } from './BrowserOneField';
import type { BrowserViewState } from './browserControl';
import type { BrowserAskTarget } from './useBrowserAnswer';
import { chordText } from './browserChord';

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
      else if (forcedAsk || mode === 'ask') rows.push({ id: 'ask:unavailable',
        ...(!observedURL ? { label: 'Nothing to ask about yet', detail: 'Open a page first.' }
          : targets.length > 1 ? { label: 'More than one agent matches', detail: 'Type more of the name after @.' }
            : { label: 'No agent matches that name', detail: 'Type @ and an agent or conversation name.' }),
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
    // [label, typed command, second line]: the second line is the command's shortcut, or what it does when it has none.
    const commands: [string, string, string][] = nativeLoading ? [['Stop loading', 'stop loading', 'Stops loading this page']] : [['Reload page', 'reload page', chordText('R')]];
    commands.push(['Go home', 'go home', 'Opens your home page'], ['Open new tab', 'open new tab', chordText('T')], ['New secure tab', 'new secure tab', chordText('Shift+N')], ['Reopen closed tab', 'reopen closed tab', chordText('Shift+T')]);
    const pinned = state.tabs.find((tab) => tab.id === state.active_tab_id)?.pinned === true;
    const query = (forcedCommand ? explicitCommand : typed).trim().toLowerCase();
    const queryVerb = query.split(/\s+/, 1)[0];
    if (state.active_tab_id && (queryVerb === 'pin' || queryVerb === 'unpin')) {
      commands.push(['Pin current tab', 'pin current tab', pinned ? 'Keeps this tab pinned' : 'A pinned tab has no close button'],
        ['Unpin current tab', 'unpin current tab', pinned ? 'Gives this tab its close button back' : 'Keeps this tab unpinned']);
    } else if (state.active_tab_id) {
      commands.push(pinned ? ['Unpin current tab', 'unpin current tab', 'Gives this tab its close button back'] : ['Pin current tab', 'pin current tab', 'A pinned tab has no close button']);
    }
    rows.push(...commands.filter(([label, value]) => {
      const valueVerb = value.split(/\s+/, 1)[0];
      if ((queryVerb === 'pin' || queryVerb === 'unpin') && (valueVerb === 'pin' || valueVerb === 'unpin') && valueVerb !== queryVerb) return false;
      return forcedCommand ? explicitCommand === '' || `${label} ${value}`.toLowerCase().includes(explicitCommand.toLowerCase()) : `${label} ${value}`.toLowerCase().includes(typed.toLowerCase());
    }).map(([label, value, detail]) => ({ id: `command:${value}`, label, detail,
        group: 'COMMAND' as const, kind: 'command' as const, value })));
    return rows.slice(0, 12);
}
